// Package release verifies the source and artifacts for a Snapforge release.
package release

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const branch = "gha"

var (
	tagPattern       = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	shaPattern       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	hashPattern      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errCoordinates   = errors.New("invalid release repository, revision or stable tag")
	errCI            = errors.New("release revision must have a successful push CI run on gha")
	errTagMissing    = errors.New("created release tag could not be verified")
	errTagConflict   = errors.New("release tag is bound to a different revision or is not a commit ref")
	errReleaseExists = errors.New("a published release already exists for the requested tag")
	errResponse      = errors.New("unexpected GitHub response")
)

// Source identifies the exact controller revision and stable release tag.
type Source struct {
	Repository string
	Revision   string
	Tag        string
}

// Reader describes the read-only operations needed by release verification.
type Reader interface {
	Get(ctx context.Context, path string, target any) error
}

// TagWriter provides the read and create operations needed to bind a tag.
type TagWriter interface {
	Reader
	Do(ctx context.Context, method, path string, body any) error
}

func (s Source) validate() error {
	if !operation.ValidRepository(s.Repository) || !shaPattern.MatchString(s.Revision) ||
		len(s.Tag) > 64 || !tagPattern.MatchString(s.Tag) {
		return errCoordinates
	}

	return nil
}

// Verify checks release eligibility without modifying GitHub.
func (s Source) Verify(ctx context.Context, client Reader) error {
	if err := s.validate(); err != nil {
		return err
	}

	if err := s.verifyCI(ctx, client); err != nil {
		return err
	}

	if _, err := s.tagBound(ctx, client); err != nil {
		return err
	}

	record, err := s.publishedRelease(ctx, client)
	if err != nil {
		return err
	}

	if record != nil {
		return errReleaseExists
	}

	return nil
}

func (s Source) publishedRelease(ctx context.Context, client Reader) (*remoteRelease, error) {
	var existing remoteRelease

	err := client.Get(ctx, s.path("/releases/tags/"+s.Tag), &existing)
	if hasStatus(err, http.StatusNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read published release: %w", err)
	}

	if existing.ID <= 0 || existing.Tag != s.Tag || existing.Draft == nil || *existing.Draft || existing.Prerelease == nil {
		return nil, fmt.Errorf("read published release: %w", errResponse)
	}

	return &existing, nil
}

func (s Source) verifyCI(ctx context.Context, client Reader) error {
	query := url.Values{
		"branch": {branch}, "event": {"push"}, "head_sha": {s.Revision}, "status": {"success"}, "per_page": {"1"},
	}

	var result struct {
		Runs []struct {
			ID         int64  `json:"id"`
			HeadSHA    string `json:"head_sha"`
			HeadBranch string `json:"head_branch"`
			Event      string `json:"event"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		} `json:"workflow_runs"`
	}

	err := client.Get(ctx, s.path("/actions/workflows/ci.yml/runs?")+query.Encode(), &result)
	if err != nil {
		return fmt.Errorf("read push CI runs: %w", err)
	}

	if result.Runs == nil {
		return fmt.Errorf("read push CI runs: %w", errResponse)
	}

	for _, run := range result.Runs {
		if run.ID > 0 && run.HeadSHA == s.Revision && run.HeadBranch == branch &&
			run.Event == "push" && run.Status == "completed" && run.Conclusion == "success" &&
			run.Repository.FullName == s.Repository {
			return nil
		}
	}

	return errCI
}

func (s Source) tagBound(ctx context.Context, client Reader) (bool, error) {
	var ref struct {
		Ref    string `json:"ref"`
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}

	err := client.Get(ctx, s.path("/git/ref/tags/"+s.Tag), &ref)
	if hasStatus(err, http.StatusNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("read exact release tag: %w", err)
	}

	if ref.Ref != "refs/tags/"+s.Tag || ref.Object.Type != "commit" || ref.Object.SHA != s.Revision {
		return false, errTagConflict
	}

	return true, nil
}

func (s Source) bindTag(ctx context.Context, client TagWriter) error {
	bound, err := s.tagBound(ctx, client)
	if err != nil || bound {
		return err
	}

	ref := struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}{Ref: "refs/tags/" + s.Tag, SHA: s.Revision}

	createErr := client.Do(ctx, http.MethodPost, s.path("/git/refs"), ref)

	bound, lookupErr := s.tagBound(ctx, client)
	if bound {
		return nil
	}

	if createErr == nil && lookupErr == nil {
		return errTagMissing
	}

	return fmt.Errorf("create release tag: %w", errors.Join(createErr, lookupErr))
}

func (s Source) path(suffix string) string {
	return "repos/" + s.Repository + suffix
}

func hasStatus(err error, status int) bool {
	var response *api.HTTPError

	return errors.As(err, &response) && response.StatusCode == status
}
