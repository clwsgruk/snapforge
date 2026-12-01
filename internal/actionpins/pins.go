// Package actionpins checks pinned Actions dependencies in a controller checkout.
package actionpins

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
)

var (
	githubComponent  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	fullSHA          = regexp.MustCompile(`^[0-9a-f]{40}$`)
	dockerDigest     = regexp.MustCompile(`^docker://[A-Za-z0-9][A-Za-z0-9./:_-]*@sha256:[0-9a-f]{64}$`)
	errSHA           = errors.New("GitHub reference must be pinned to a full commit SHA")
	errGitHubRef     = errors.New("invalid GitHub dependency reference")
	errDockerRef     = errors.New("pin Docker dependencies to a sha256 image digest")
	errCommitMissing = errors.New("does not resolve to a commit")
	errCommitResult  = errors.New("GitHub returned a different or missing commit SHA")
)

// GitHub reads the GitHub REST commit resource. A 404 indicates a missing commit.
type GitHub interface {
	Get(ctx context.Context, path string, target any) error
}

type commitResponse struct {
	SHA string `json:"sha"`
}

type commit struct {
	repository string
	sha        string
}

// Check validates workflow and composite references under repository and
// verifies each unique GitHub repository and SHA with client.
func Check(ctx context.Context, repository string, client GitHub) error {
	references, err := discover(repository)
	if err != nil {
		return err
	}

	results := make(map[commit]error)

	var problems []error

	for _, ref := range references {
		if problem := checkReference(ctx, client, results, ref); problem != nil {
			problems = append(problems, ref.wrap(problem))
		}
	}

	return errors.Join(problems...)
}

func checkReference(ctx context.Context, client GitHub, results map[commit]error, ref reference) error {
	if strings.HasPrefix(ref.value, "docker://") {
		if ref.workflow || !dockerDigest.MatchString(ref.value) {
			return errDockerRef
		}

		return nil
	}

	pin, err := parseGitHub(ref)
	if err != nil {
		return err
	}

	if result, seen := results[pin]; seen {
		return result
	}

	result := verifyCommit(ctx, client, pin)
	results[pin] = result

	return result
}

func parseGitHub(ref reference) (commit, error) {
	target, sha, _ := strings.Cut(ref.value, "@")
	if !fullSHA.MatchString(sha) {
		return commit{}, errSHA
	}

	components := strings.Split(target, "/")
	if len(components) < 2 {
		return commit{}, errGitHubRef
	}

	for _, component := range components {
		if !githubComponent.MatchString(component) || component == "." || component == ".." {
			return commit{}, errGitHubRef
		}
	}

	if ref.workflow && (len(components) != 5 || !workflowPath(strings.Join(components[2:], "/"))) {
		return commit{}, errGitHubRef
	}

	return commit{repository: strings.ToLower(strings.Join(components[:2], "/")), sha: sha}, nil
}

func verifyCommit(ctx context.Context, client GitHub, pin commit) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("verify %s at %s: %w", pin.repository, pin.sha, err)
	}

	var response commitResponse

	err := client.Get(ctx, "repos/"+pin.repository+"/commits/"+pin.sha, &response)
	if err != nil {
		var httpErr *api.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%s at %s %w: HTTP %d", pin.repository, pin.sha, errCommitMissing, httpErr.StatusCode)
		}

		return fmt.Errorf("could not verify %s at %s: %w", pin.repository, pin.sha, err)
	}

	if response.SHA != pin.sha {
		return fmt.Errorf("could not verify %s at %s: %w", pin.repository, pin.sha, errCommitResult)
	}

	return nil
}
