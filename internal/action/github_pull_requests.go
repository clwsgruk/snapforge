package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/github"
)

var (
	errChangedTargetBranch  = errors.New("target default branch changed after remediation approval was prepared")
	errChangedStagingBranch = errors.New("staging branch changed after remediation approval was prepared")
)

// GitHubPullRequests submits or reconciles approved proposals with the authenticated gh CLI.
type GitHubPullRequests struct {
	BeforeSubmit func(context.Context) error
	cli          github.RepositoryCLI
}

// SubmitInput identifies an already-approved, immutable staging commit.
type SubmitInput struct {
	Repository        string
	StagingRepository string
	Branch            string
	StagingCommitSHA  string
	BaseSHA           string
	Title             string
	Body              string
}

// Submit creates a ready-for-review pull request for an approved staging commit.
func (s GitHubPullRequests) Submit(ctx context.Context, input SubmitInput) (string, error) {
	branch, sha, err := s.cli.DefaultHead(ctx, input.Repository)
	if err != nil {
		return "", err
	}

	if sha != input.BaseSHA {
		return "", errChangedTargetBranch
	}

	stagingSHA, err := s.cli.BranchHead(ctx, input.StagingRepository, input.Branch)
	if err != nil {
		return "", err
	}

	if stagingSHA != input.StagingCommitSHA {
		return "", errChangedStagingBranch
	}

	owner, _, _ := strings.Cut(input.StagingRepository, "/")

	existing, err := s.findApprovedPullRequest(ctx, input, branch, owner)
	if err != nil || existing != "" {
		return existing, err
	}

	if s.BeforeSubmit != nil {
		if err := s.BeforeSubmit(ctx); err != nil {
			return "", err
		}
	}

	url, err := s.cli.Command(ctx, "pr", "create", "--repo", input.Repository, "--base", branch,
		"--head", owner+":"+input.Branch, "--title", input.Title, "--body", input.Body)
	if err == nil {
		return strings.TrimSpace(url), nil
	}

	// A failed response may follow a successful creation. Reconcile by the
	// immutable fork commit before returning an uncertain result.
	existing, lookupErr := s.findApprovedPullRequest(ctx, input, branch, owner)
	if lookupErr == nil && existing != "" {
		return existing, nil
	}

	return "", errors.Join(err, lookupErr)
}

// FindApprovedPullRequest looks up a PR by its exact fork commit and target
// branch. It performs no mutation and can reconcile an uncertain submission.
func (s GitHubPullRequests) FindApprovedPullRequest(ctx context.Context, input SubmitInput) (string, error) {
	branch, _, err := s.cli.DefaultHead(ctx, input.Repository)
	if err != nil {
		return "", err
	}

	owner, _, _ := strings.Cut(input.StagingRepository, "/")

	return s.findApprovedPullRequest(ctx, input, branch, owner)
}

func (s GitHubPullRequests) findApprovedPullRequest(ctx context.Context, input SubmitInput, branch, owner string) (string, error) {
	response, err := s.cli.Command(ctx, "api", "repos/"+input.Repository+"/pulls",
		"--method", "GET", "--paginate", "--slurp",
		"-f", "state=all", "-f", "head="+owner+":"+input.Branch, "-f", "base="+branch)
	if err != nil {
		return "", err
	}

	type pullRef struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	}

	var pages [][]struct {
		URL  string  `json:"html_url"`
		Head pullRef `json:"head"`
		Base pullRef `json:"base"`
	}
	if err := json.Unmarshal([]byte(response), &pages); err != nil {
		return "", fmt.Errorf("decode pull request lookup: %w", err)
	}

	for _, page := range pages {
		for _, pull := range page {
			if strings.EqualFold(pull.Head.Repo.FullName, input.StagingRepository) && pull.Head.Ref == input.Branch &&
				pull.Head.SHA == input.StagingCommitSHA && strings.EqualFold(pull.Base.Repo.FullName, input.Repository) &&
				pull.Base.Ref == branch && pull.URL != "" {
				return pull.URL, nil
			}
		}
	}

	return "", nil
}
