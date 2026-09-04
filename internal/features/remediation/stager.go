package remediation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// StageInput identifies validated local changes that may be pushed to an operator-owned fork.
type StageInput struct {
	Repository string
	PatchPath  string
	FindingID  string
	Summary    string
	BaseSHA    string
}

// StageResult binds a fork commit without opening a pull request.
type StageResult struct {
	Repository string
	Branch     string
	CommitSHA  string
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

// Stager owns authenticated GitHub staging and submission; agent containers never receive these credentials.
type Stager interface {
	Stage(context.Context, StageInput) (StageResult, error)
	CurrentBase(context.Context, string) (branch, sha string, err error)
	Submit(context.Context, SubmitInput) (string, error)
}

// GitHubStager uses the authenticated gh and git clients in the harness process.
type GitHubStager struct {
	Owner         string
	WorkspaceRoot string
}

// Stage commits local changes and pushes them to an owner-specific fork without creating a PR.
func (s GitHubStager) Stage(ctx context.Context, input StageInput) (StageResult, error) {
	name, err := repositoryName(input.Repository)
	if err != nil {
		return StageResult{}, err
	}
	if strings.TrimSpace(s.Owner) == "" {
		return StageResult{}, errors.New("staging fork owner is required")
	}
	if s.WorkspaceRoot == "" || input.PatchPath == "" || input.BaseSHA == "" {
		return StageResult{}, errors.New("staging workspace, patch, and base SHA are required")
	}
	workspace := filepath.Join(s.WorkspaceRoot, safeBranch(input.FindingID))
	if _, err := os.Stat(filepath.Join(workspace, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(s.WorkspaceRoot, 0o750); err != nil {
			return StageResult{}, err
		}
		if _, err := output(ctx, "git", "clone", "--filter=blob:none", "https://github.com/"+input.Repository+".git", workspace); err != nil {
			return StageResult{}, err
		}
		if _, err := outputIn(ctx, workspace, "git", "fetch", "origin", input.BaseSHA); err != nil {
			return StageResult{}, err
		}
		if _, err := outputIn(ctx, workspace, "git", "checkout", "--detach", input.BaseSHA); err != nil {
			return StageResult{}, err
		}
		if _, err := outputIn(ctx, workspace, "git", "apply", "--index", input.PatchPath); err != nil {
			return StageResult{}, fmt.Errorf("apply agent patch in clean staging checkout: %w", err)
		}
	}
	fork := s.Owner + "/" + name
	if _, err := output(ctx, "gh", "repo", "view", fork, "--json", "name"); err != nil {
		if _, err := output(ctx, "gh", "repo", "fork", input.Repository, "--clone=false"); err != nil {
			return StageResult{}, fmt.Errorf("create staging fork: %w", err)
		}
		if _, err := output(ctx, "gh", "repo", "view", fork, "--json", "name"); err != nil {
			return StageResult{}, fmt.Errorf("authenticated GitHub actor did not create expected fork %s: %w", fork, err)
		}
	}
	branch := "maintenance/" + safeBranch(input.FindingID)
	commands := [][]string{
		{"config", "user.name", "Snapcrafters maintenance"},
		{"config", "user.email", "maintenance@snapcrafters.org"},
		{"checkout", "-B", branch},
		{"add", "--all"},
	}
	for _, arguments := range commands {
		if _, err := outputIn(ctx, workspace, "git", arguments...); err != nil {
			return StageResult{}, err
		}
	}
	status, err := outputIn(ctx, workspace, "git", "status", "--porcelain")
	if err != nil {
		return StageResult{}, err
	}
	head, err := outputIn(ctx, workspace, "git", "rev-parse", "HEAD")
	if err != nil {
		return StageResult{}, err
	}
	if strings.TrimSpace(status) == "" && strings.TrimSpace(head) == input.BaseSHA {
		return StageResult{}, errors.New("agent remediation produced no repository changes")
	}
	if strings.TrimSpace(status) != "" {
		if _, err := outputIn(ctx, workspace, "git", "commit", "-m", input.Summary); err != nil {
			return StageResult{}, err
		}
	}
	remote := "https://github.com/" + fork + ".git"
	_, _ = outputIn(ctx, workspace, "git", "remote", "remove", "maintenance-fork") // Absence is expected on the first attempt.
	if _, err := outputIn(ctx, workspace, "git", "remote", "add", "maintenance-fork", remote); err != nil {
		return StageResult{}, err
	}
	sha, err := outputIn(ctx, workspace, "git", "rev-parse", "HEAD")
	if err != nil {
		return StageResult{}, err
	}
	remoteSHA, _ := outputIn(ctx, workspace, "git", "ls-remote", "maintenance-fork", "refs/heads/"+branch) // A missing remote branch is expected initially.
	if !strings.HasPrefix(remoteSHA, strings.TrimSpace(sha)+"\t") {
		if _, err := outputIn(ctx, workspace, "git", "push", "--force-with-lease", "maintenance-fork", "HEAD:refs/heads/"+branch); err != nil {
			return StageResult{}, err
		}
	}
	return StageResult{Repository: fork, Branch: branch, CommitSHA: strings.TrimSpace(sha)}, err
}

// CurrentBase returns the target repository's current default branch and commit.
func (GitHubStager) CurrentBase(ctx context.Context, repository string) (string, string, error) {
	branch, err := output(ctx, "gh", "repo", "view", repository, "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name")
	if err != nil {
		return "", "", err
	}
	branch = strings.TrimSpace(branch)
	sha, err := output(ctx, "gh", "api", "repos/"+repository+"/git/ref/heads/"+branch, "--jq", ".object.sha")
	return branch, strings.TrimSpace(sha), err
}

// Submit creates a ready-for-review pull request for an approved staging commit.
func (GitHubStager) Submit(ctx context.Context, input SubmitInput) (string, error) {
	branch, sha, err := (GitHubStager{}).CurrentBase(ctx, input.Repository)
	if err != nil {
		return "", err
	}
	if sha != input.BaseSHA {
		return "", errors.New("target default branch changed after remediation approval was prepared")
	}
	stagingSHA, err := output(ctx, "gh", "api", "repos/"+input.StagingRepository+"/git/ref/heads/"+input.Branch, "--jq", ".object.sha")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(stagingSHA) != input.StagingCommitSHA {
		return "", errors.New("staging branch changed after remediation approval was prepared")
	}
	owner := strings.Split(input.StagingRepository, "/")[0]
	existing, err := output(ctx, "gh", "pr", "list", "--repo", input.Repository, "--state", "open", "--head", owner+":"+input.Branch,
		"--json", "url", "--jq", ".[0].url")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(existing) != "" {
		return strings.TrimSpace(existing), nil
	}
	url, err := output(ctx, "gh", "pr", "create", "--repo", input.Repository, "--base", branch,
		"--head", owner+":"+input.Branch, "--title", input.Title, "--body", input.Body)
	return strings.TrimSpace(url), err
}

func repositoryName(repository string) (string, error) {
	parts := strings.Split(repository, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", errors.New("repository must be owner/name")
	}
	return parts[1], nil
}

func safeBranch(value string) string {
	value = strings.NewReplacer(":", "-", "/", "-", " ", "-").Replace(strings.ToLower(value))
	value = strings.Trim(value, "-.")
	if len(value) > 80 {
		value = value[:80]
	}
	return value
}

func output(ctx context.Context, name string, arguments ...string) (string, error) {
	return outputIn(ctx, "", name, arguments...)
}

func outputIn(ctx context.Context, directory, name string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, name, arguments...)
	command.Dir = filepath.Clean(directory)
	if directory == "" {
		command.Dir = ""
	}
	data, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(arguments, " "), err, strings.TrimSpace(string(data)))
	}
	return string(data), nil
}
