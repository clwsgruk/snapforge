// Package databranch reads and verifies data-branch state pinned to a Git commit.
package databranch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const (
	publisherBotID    = 363120791
	publisherBotLogin = "snapforge-publisher[bot]"
	publisherBotType  = "Bot"
	publisherBotEmail = "363120791+snapforge-publisher[bot]@users.noreply.github.com"
	webFlowID         = 19864447
	webFlowLogin      = "web-flow"
	webFlowType       = "User"
	webFlowEmail      = "noreply@github.com"
)

const (
	// Ref is the canonical ref for published state.
	Ref = "refs/heads/data"
	// DashboardPath is the published snapshot file in each data revision.
	DashboardPath = "dashboard.json"
	// ReadTimeout bounds a poll of the published state.
	ReadTimeout = 30 * time.Second
)

var (
	errDataHead      = errors.New("invalid data-branch head")
	errUntrustedHead = errors.New("untrusted data-branch head")
	commitSHA        = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

// Client supplies ref and commit metadata and reads raw contents pinned to a commit.
type Client interface {
	Get(context.Context, string, any) error
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// Reader identifies the source repository and paths. Empty StateRef and SnapshotPath use the canonical locations.
type Reader struct {
	Repository   string
	StateRef     string
	SnapshotPath string
}

// Revision carries the decoded snapshot, its pinned SHA, and publisher trust metadata.
type Revision struct {
	SHA          string
	Dashboard    snapshot.Dashboard
	Trusted      bool
	TrustWarning string
}

// Current resolves and verifies a fresh revision without falling back to cached state.
func (r Reader) Current(ctx context.Context, client Client) (Revision, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()

	sha, err := r.Resolve(ctx, client)
	if err != nil {
		return Revision{}, err
	}

	return r.ReadPinned(ctx, client, sha)
}

// ResolveTrusted verifies the current data head and returns its pinned SHA.
// Callers can read specific records at that SHA without loading dashboard.json.
func (r Reader) ResolveTrusted(ctx context.Context, client Client) (string, error) {
	sha, err := r.Resolve(ctx, client)
	if err != nil {
		return "", err
	}

	return sha, r.VerifyCommit(ctx, client, sha)
}

// VerifyCommit checks the publisher identity and GitHub signature of a pinned commit.
func (r Reader) VerifyCommit(ctx context.Context, client Client, sha string) error {
	if !commitSHA.MatchString(sha) {
		return fmt.Errorf("%w: expected a full commit SHA", errDataHead)
	}

	trusted, warning, err := r.verifyHead(ctx, client, sha)
	if err != nil {
		return err
	}

	if !trusted {
		return fmt.Errorf("%w: %s", errUntrustedHead, warning)
	}

	return nil
}

// Resolve returns the full SHA of the configured branch ref.
func (r Reader) Resolve(ctx context.Context, client Client) (string, error) {
	ref := r.StateRef
	if ref == "" {
		ref = Ref
	}

	path := "repos/" + r.Repository + "/git/ref/" + escapeRef(strings.TrimPrefix(ref, "refs/"))

	var reference struct {
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}

	if err := client.Get(ctx, path, &reference); err != nil {
		return "", fmt.Errorf("resolve %s: %w", ref, err)
	}

	if reference.Object.Type != "commit" || !commitSHA.MatchString(reference.Object.SHA) {
		return "", fmt.Errorf("%w: expected a commit SHA, got type %q SHA %q", errDataHead, reference.Object.Type, reference.Object.SHA)
	}

	return strings.ToLower(reference.Object.SHA), nil
}

// ReadPinned checks the publisher identity for the pinned commit and decodes its snapshot.
// Callers must require Trusted before using a revision to authorize a write.
func (r Reader) ReadPinned(ctx context.Context, client Client, sha string) (Revision, error) {
	if !commitSHA.MatchString(sha) {
		return Revision{}, fmt.Errorf("%w: expected a full commit SHA", errDataHead)
	}

	trusted, warning, err := r.verifyHead(ctx, client, sha)
	if err != nil {
		return Revision{}, err
	}

	dashboard, err := r.LoadPinned(ctx, client, sha)
	if err != nil {
		return Revision{}, err
	}

	return Revision{SHA: sha, Dashboard: dashboard, Trusted: trusted, TrustWarning: warning}, nil
}

// LoadPinned decodes the snapshot at sha without verifying its publisher.
// Consumers that authorize writes use ReadPinned or Current instead.
func (r Reader) LoadPinned(ctx context.Context, client Client, sha string) (snapshot.Dashboard, error) {
	data, err := r.FetchPinned(ctx, client, sha)
	if err != nil {
		return snapshot.Dashboard{}, err
	}

	dashboard, err := snapshot.DecodeDashboard(data)
	if err != nil {
		return snapshot.Dashboard{}, fmt.Errorf("validate %s at %s: %w", r.dashboardPath(), sha, err)
	}

	return dashboard, nil
}

// FetchPinned obtains only the raw snapshot bytes. It does not verify trust or decode the snapshot.
func (r Reader) FetchPinned(ctx context.Context, client Client, sha string) ([]byte, error) {
	if !commitSHA.MatchString(sha) {
		return nil, fmt.Errorf("%w: expected a full commit SHA", errDataHead)
	}

	path := r.dashboardPath()

	data, err := client.RawContents(ctx, r.Repository, path, sha)
	if err != nil {
		return nil, fmt.Errorf("fetch %s at %s: %w", path, sha, err)
	}

	return data, nil
}

func (r Reader) dashboardPath() string {
	if r.SnapshotPath == "" {
		return DashboardPath
	}

	return r.SnapshotPath
}

func (r Reader) verifyHead(ctx context.Context, client Client, sha string) (bool, string, error) {
	var commit struct {
		SHA    string `json:"sha"`
		Commit struct {
			Author struct {
				Email string `json:"email"`
			} `json:"author"`
			Committer struct {
				Email string `json:"email"`
			} `json:"committer"`
			Verification struct {
				Verified bool `json:"verified"`
			} `json:"verification"`
		} `json:"commit"`
		Author *struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"author"`
		Committer *struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"committer"`
	}

	if err := client.Get(ctx, "repos/"+r.Repository+"/commits/"+sha, &commit); err != nil {
		return false, "", fmt.Errorf("verify data commit %s: %w", sha, err)
	}

	if !strings.EqualFold(commit.SHA, sha) {
		return false, "", fmt.Errorf("%w: commit API returned %s for %s", errDataHead, commit.SHA, sha)
	}

	trusted := commit.Author != nil && commit.Committer != nil && trustedPublisher(
		commitIdentity{
			id: commit.Author.ID, login: commit.Author.Login, accountType: commit.Author.Type, email: commit.Commit.Author.Email,
		},
		commitIdentity{
			id: commit.Committer.ID, login: commit.Committer.Login, accountType: commit.Committer.Type, email: commit.Commit.Committer.Email,
		},
		commit.Commit.Verification.Verified,
	)
	if trusted {
		return true, "", nil
	}

	warning := fmt.Sprintf(
		"Untrusted data commit %s: expected a GitHub-signed commit authored by %s (user id %d) with the web-flow committer. Snapshot is read-only.",
		sha, publisherBotLogin, publisherBotID,
	)

	return false, warning, nil
}

type commitIdentity struct {
	id          int64
	login       string
	accountType string
	email       string
}

func trustedPublisher(author, committer commitIdentity, verified bool) bool {
	publisherAuthored := author.id == publisherBotID && author.login == publisherBotLogin &&
		author.accountType == publisherBotType && author.email == publisherBotEmail
	gitHubCommitted := committer.id == webFlowID && committer.login == webFlowLogin &&
		committer.accountType == webFlowType && committer.email == webFlowEmail

	return publisherAuthored && gitHubCommitted && verified
}

func escapeRef(ref string) string {
	segments := strings.Split(ref, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}

	return strings.Join(segments, "/")
}
