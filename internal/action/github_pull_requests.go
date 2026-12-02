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
	errChangedTargetBranch   = errors.New("target default branch changed after remediation approval was prepared")
	errUnverifiedPullRequest = errors.New("GitHub did not confirm the approved pull request base and head")
	errChangedStagingBranch  = errors.New("staging branch changed after remediation approval was prepared")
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
	branch, err := s.approvedBranch(ctx, input)
	if err != nil {
		return "", err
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

	latestBranch, err := s.approvedBranch(ctx, input)
	if err != nil {
		return "", err
	}

	if latestBranch != branch {
		return "", errChangedTargetBranch
	}

	response, err := s.cli.Command(ctx, "api", "repos/"+input.Repository+"/pulls", "--method", "POST",
		"-f", "base="+branch, "-f", "head="+owner+":"+input.Branch, "-f", "title="+input.Title, "-f", "body="+input.Body)
	if err == nil {
		return verifyCreatedPullRequest(response, input, branch)
	}

	// A failed response may follow a successful creation. Reconcile by the
	// immutable fork commit before returning an uncertain result.
	existing, lookupErr := s.findApprovedPullRequest(ctx, input, branch, owner)
	if lookupErr == nil && existing != "" {
		return existing, nil
	}

	return "", errors.Join(err, lookupErr)
}

func (s GitHubPullRequests) approvedBranch(ctx context.Context, input SubmitInput) (string, error) {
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

	return branch, nil
}

type pullRef struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type approvedPullRequest struct {
	URL  string  `json:"html_url"`
	Head pullRef `json:"head"`
	Base pullRef `json:"base"`
}

func (pull approvedPullRequest) matches(input SubmitInput, branch string) bool {
	return strings.EqualFold(pull.Head.Repo.FullName, input.StagingRepository) && pull.Head.Ref == input.Branch &&
		pull.Head.SHA == input.StagingCommitSHA && strings.EqualFold(pull.Base.Repo.FullName, input.Repository) &&
		pull.Base.Ref == branch && pull.Base.SHA == input.BaseSHA && pull.URL != ""
}

func verifyCreatedPullRequest(data string, input SubmitInput, branch string) (string, error) {
	var pull approvedPullRequest
	if err := json.Unmarshal([]byte(data), &pull); err != nil || !pull.matches(input, branch) {
		return "", errUnverifiedPullRequest
	}

	return pull.URL, nil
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

	var pages [][]approvedPullRequest
	if err := json.Unmarshal([]byte(response), &pages); err != nil {
		return "", fmt.Errorf("decode pull request lookup: %w", err)
	}

	for _, page := range pages {
		for _, pull := range page {
			if pull.matches(input, branch) {
				return pull.URL, nil
			}
		}
	}

	return "", nil
}
