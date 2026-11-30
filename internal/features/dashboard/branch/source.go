// Package branch reads and projects the dashboard at the data branch head.
package branch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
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
	pollTimeout       = 30 * time.Second
)

var (
	// ErrNoSnapshot reports that the first successful snapshot has not loaded.
	ErrNoSnapshot = errors.New("no data-branch dashboard snapshot is available")
	errDataHead   = errors.New("invalid data-branch head")
	commitSHA     = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

// Client is the GitHub read surface used by the snapshot cache.
type Client interface {
	Get(context.Context, string, any) error
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// ClientProvider returns a client with a fresh installation token for one poll.
type ClientProvider interface {
	Client(context.Context) (Client, error)
}

// ClientProviderFunc adapts a function to ClientProvider.
type ClientProviderFunc func(context.Context) (Client, error)

// Client calls f.
func (f ClientProviderFunc) Client(ctx context.Context) (Client, error) {
	return f(ctx)
}

// SourceOptions configures one repository's data-branch reader.
type SourceOptions struct {
	Repository   string
	StateRef     string
	SnapshotPath string
	Now          func() time.Time
}

// Source resolves the branch head on every poll and caches dashboard.json by
// commit SHA. Polls are serialized so concurrent browser requests cannot fetch
// the same revision more than once.
type Source struct {
	clients      ClientProvider
	repository   string
	stateRef     string
	snapshotPath string
	now          func() time.Time

	mu         sync.Mutex
	cached     *entry
	stale      bool
	fetchError string
}

type entry struct {
	sha          string
	dashboard    snapshot.Dashboard
	trusted      bool
	trustWarning string
}

// NewSource constructs an empty data-branch snapshot cache.
func NewSource(clients ClientProvider, options SourceOptions) *Source {
	now := options.Now
	if now == nil {
		now = time.Now
	}

	return &Source{
		clients: clients, repository: options.Repository, stateRef: options.StateRef, snapshotPath: options.SnapshotPath, now: now,
	}
}

// Current polls the data ref and returns the latest validated projection. A
// failed refresh returns a stale cached view; before the first success it
// returns ErrNoSnapshot with a distinct initial-fetch diagnostic.
func (s *Source) Current(ctx context.Context) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()

	s.mu.Lock()
	defer s.mu.Unlock()

	view, err := s.refresh(ctx)
	if err == nil {
		s.stale = false
		s.fetchError = ""

		return view, nil
	}

	diagnostic := operation.Diagnostic(err.Error())
	s.stale = s.cached != nil

	s.fetchError = diagnostic
	if s.cached == nil {
		return View{FetchError: diagnostic, MutationsEnabled: false}, fmt.Errorf("%w: %s", ErrNoSnapshot, diagnostic)
	}

	view = s.view(*s.cached)
	view.Stale = true
	view.FetchError = diagnostic
	view.MutationsEnabled = false

	return view, nil
}

// Cached returns the current in-memory state without contacting GitHub. Health
// checks use it so monitoring the process cannot amplify API requests.
func (s *Source) Cached() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached == nil {
		diagnostic := s.fetchError
		if diagnostic == "" {
			diagnostic = "snapshot has not been fetched"
		}

		return View{FetchError: diagnostic, MutationsEnabled: false}, ErrNoSnapshot
	}

	view := s.view(*s.cached)
	view.Stale = s.stale
	view.FetchError = s.fetchError
	view.MutationsEnabled = false

	return view, nil
}

func (s *Source) refresh(ctx context.Context) (View, error) {
	client, err := s.clients.Client(ctx)
	if err != nil {
		return View{}, fmt.Errorf("create GitHub read client: %w", err)
	}

	sha, err := s.resolveHead(ctx, client)
	if err != nil {
		return View{}, err
	}

	if s.cached != nil && s.cached.sha == sha {
		return s.view(*s.cached), nil
	}

	trusted, warning, err := s.verifyHead(ctx, client, sha)
	if err != nil {
		return View{}, err
	}

	data, err := client.RawContents(ctx, s.repository, s.snapshotPath, sha)
	if err != nil {
		return View{}, fmt.Errorf("fetch dashboard.json at %s: %w", sha, err)
	}

	dashboard, err := snapshot.DecodeDashboard(data)
	if err != nil {
		return View{}, fmt.Errorf("validate dashboard.json at %s: %w", sha, err)
	}

	s.cached = &entry{sha: sha, dashboard: dashboard, trusted: trusted, trustWarning: warning}

	return s.view(*s.cached), nil
}

func (s *Source) resolveHead(ctx context.Context, client Client) (string, error) {
	path := "repos/" + s.repository + "/git/ref/" + escapeRef(strings.TrimPrefix(s.stateRef, "refs/"))

	var reference struct {
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}

	if err := client.Get(ctx, path, &reference); err != nil {
		return "", fmt.Errorf("resolve %s: %w", s.stateRef, err)
	}

	if reference.Object.Type != "commit" || !commitSHA.MatchString(reference.Object.SHA) {
		return "", fmt.Errorf("%w: expected a commit SHA, got type %q SHA %q", errDataHead, reference.Object.Type, reference.Object.SHA)
	}

	return strings.ToLower(reference.Object.SHA), nil
}

func (s *Source) verifyHead(ctx context.Context, client Client, sha string) (bool, string, error) {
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

	if err := client.Get(ctx, "repos/"+s.repository+"/commits/"+sha, &commit); err != nil {
		return false, "", fmt.Errorf("verify data commit %s: %w", sha, err)
	}

	if !matchingCommitSHA(commit.SHA, sha) {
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

func matchingCommitSHA(got, want string) bool {
	return commitSHA.MatchString(got) && strings.EqualFold(got, want)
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
