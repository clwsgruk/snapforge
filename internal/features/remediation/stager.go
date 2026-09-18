package remediation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/agent"
)

var (
	errInvalidCommitSubject   = errors.New("commit subject must be a single line of at most 99 columns")
	errMissingForkOwner       = errors.New("staging fork owner is required")
	errIncompleteStagingInput = errors.New("staging workspace, patch, and base SHA are required")
	errNoRepositoryChanges    = errors.New("agent remediation produced no repository changes")
	errInvalidStagingRef      = errors.New("unexpected staging branch reference")
	errStagingTreeMismatch    = errors.New("staging branch does not match validated tree and base")
	errStagingPlanMismatch    = errors.New("staging branch does not match commit plan")
	errChangedTargetBranch    = errors.New("target default branch changed after remediation approval was prepared")
	errChangedStagingBranch   = errors.New("staging branch changed after remediation approval was prepared")
	errInvalidRepository      = errors.New("repository must be owner/name")
)

// StageInput identifies validated local changes that may be pushed to an operator-owned fork.
type StageInput struct {
	Repository string
	PatchPath  string
	FindingID  string
	Summary    string
	Commits    []agent.Commit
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
	command       func(context.Context, string, string, ...string) (string, error)
}

// Stage commits local changes and pushes them to an owner-specific fork without creating a PR.
func (s GitHubStager) Stage(ctx context.Context, input StageInput) (StageResult, error) {
	// Normalize before deriving branch identity, so retries bind the messages
	// that will actually be committed rather than the agent's original wrapping.
	input.Commits = append([]agent.Commit(nil), input.Commits...)
	for i := range input.Commits {
		body, err := wrapCommitBody(input.Commits[i].Body)
		if err != nil {
			return StageResult{}, fmt.Errorf("format commit %d: %w", i+1, err)
		}

		input.Commits[i].Body = body
	}

	if len(input.Commits) == 0 && (utf8.RuneCountInString(input.Summary) > commitMessageWidth || strings.ContainsAny(input.Summary, "\r\n\t")) {
		return StageResult{}, errInvalidCommitSubject
	}

	name, err := repositoryName(input.Repository)
	if err != nil {
		return StageResult{}, err
	}

	if strings.TrimSpace(s.Owner) == "" {
		return StageResult{}, errMissingForkOwner
	}

	if s.WorkspaceRoot == "" || input.PatchPath == "" || input.BaseSHA == "" {
		return StageResult{}, errIncompleteStagingInput
	}

	mkdirAllErr := os.MkdirAll(s.WorkspaceRoot, 0o750)
	if mkdirAllErr != nil {
		return StageResult{}, fmt.Errorf("create staging root: %w", mkdirAllErr)
	}

	workspace, err := os.MkdirTemp(s.WorkspaceRoot, "stage-")
	if err != nil {
		return StageResult{}, fmt.Errorf("create isolated staging checkout: %w", err)
	}

	defer func() { _ = os.RemoveAll(workspace) }() // Only this invocation's private temporary checkout is disposable.

	_, runErr := s.run(ctx, "", "git", "clone", "--filter=blob:none", "https://github.com/"+input.Repository+".git", workspace)
	if runErr != nil {
		return StageResult{}, runErr
	}

	_, runErr2 := s.run(ctx, workspace, "git", "fetch", "origin", input.BaseSHA)
	if runErr2 != nil {
		return StageResult{}, runErr2
	}

	_, runErr3 := s.run(ctx, workspace, "git", "checkout", "--detach", input.BaseSHA)
	if runErr3 != nil {
		return StageResult{}, runErr3
	}

	_, runErr4 := s.run(ctx, workspace, "git", "apply", "--index", input.PatchPath)
	if runErr4 != nil {
		return StageResult{}, fmt.Errorf("apply validated patch in fresh staging checkout: %w", runErr4)
	}

	fork := s.Owner + "/" + name

	_, runErr5 := s.run(ctx, "", "gh", "repo", "view", fork, "--json", "name")
	if runErr5 != nil {
		_, runErr6 := s.run(ctx, "", "gh", "repo", "fork", input.Repository, "--clone=false")
		if runErr6 != nil {
			return StageResult{}, fmt.Errorf("create staging fork: %w", runErr6)
		}

		_, runErr7 := s.run(ctx, "", "gh", "repo", "view", fork, "--json", "name")
		if runErr7 != nil {
			return StageResult{}, fmt.Errorf("authenticated GitHub actor did not create expected fork %s: %w", fork, runErr7)
		}
	}

	tree, err := s.run(ctx, workspace, "git", "write-tree")
	if err != nil {
		return StageResult{}, err
	}

	tree = strings.TrimSpace(tree)

	plan, err := json.Marshal(input.Commits)
	if err != nil {
		return StageResult{}, fmt.Errorf("encode commit plan: %w", err)
	}

	identityInput := input.Repository + "\x00" + input.BaseSHA + "\x00" + tree
	if len(input.Commits) > 0 {
		identityInput += "\x00" + string(plan)
	}

	identity := sha256.Sum256([]byte(identityInput))
	branch := "maintenance/" + safeBranch(input.FindingID) + fmt.Sprintf("-%x", identity[:8])

	commands := [][]string{
		{"config", "user.name", "clwsgruk"},
		{"config", "user.email", "clwsgruk@agentmail.to"},
		{"checkout", "-B", branch},
	}
	for _, arguments := range commands {
		_, runErr8 := s.run(ctx, workspace, "git", arguments...)
		if runErr8 != nil {
			return StageResult{}, runErr8
		}
	}

	status, err := s.run(ctx, workspace, "git", "status", "--porcelain")
	if err != nil {
		return StageResult{}, err
	}

	head, err := s.run(ctx, workspace, "git", "rev-parse", "HEAD")
	if err != nil {
		return StageResult{}, err
	}

	if strings.TrimSpace(status) == "" && strings.TrimSpace(head) == input.BaseSHA {
		return StageResult{}, errNoRepositoryChanges
	}

	if strings.TrimSpace(status) != "" {
		commitChangesErr := s.commitChanges(ctx, workspace, input, tree)
		if commitChangesErr != nil {
			return StageResult{}, commitChangesErr
		}
	}

	remote := "https://github.com/" + fork + ".git"

	_, runErr9 := s.run(ctx, workspace, "git", "remote", "add", "maintenance-fork", remote)
	if runErr9 != nil {
		return StageResult{}, runErr9
	}

	sha, err := s.run(ctx, workspace, "git", "rev-parse", "HEAD")
	if err != nil {
		return StageResult{}, err
	}

	remoteRef, err := s.run(ctx, workspace, "git", "ls-remote", "maintenance-fork", "refs/heads/"+branch)
	if err != nil {
		return StageResult{}, fmt.Errorf("inspect staging branch: %w", err)
	}

	if fields := strings.Fields(remoteRef); len(fields) > 0 {
		if len(fields) != 2 || fields[1] != "refs/heads/"+branch {
			return StageResult{}, errInvalidStagingRef
		}

		_, runErr10 := s.run(ctx, workspace, "git", "fetch", "maintenance-fork", fields[0])
		if runErr10 != nil {
			return StageResult{}, runErr10
		}

		bound, err := s.run(ctx, workspace, "git", "show", "-s", "--format=%T", fields[0])
		if err != nil {
			return StageResult{}, err
		}

		if strings.TrimSpace(bound) != tree {
			return StageResult{}, errStagingTreeMismatch
		}

		_, runErr11 := s.run(ctx, workspace, "git", "merge-base", "--is-ancestor", input.BaseSHA, fields[0])
		if runErr11 != nil {
			return StageResult{}, errStagingTreeMismatch
		}
		// Compare all parent trees and descriptions, so retries cannot reuse a
		// branch with a different commit split or messages.
		format := "--format=%T %s%n%b"

		local, err := s.run(ctx, workspace, "git", "log", "--reverse", format, input.BaseSHA+"..HEAD")
		if err != nil {
			return StageResult{}, err
		}

		remote, err := s.run(ctx, workspace, "git", "log", "--reverse", format, input.BaseSHA+".."+fields[0])
		if err != nil {
			return StageResult{}, err
		}

		if local != remote {
			return StageResult{}, errStagingPlanMismatch
		}

		return StageResult{Repository: fork, Branch: branch, CommitSHA: fields[0]}, nil
	}
	// An explicit empty lease only permits creation; a concurrent branch update fails closed.
	_, runErr12 := s.run(ctx, workspace, "git", "push", "--force-with-lease=refs/heads/"+branch+":", "maintenance-fork", "HEAD:refs/heads/"+branch)
	if runErr12 != nil {
		return StageResult{}, runErr12
	}

	return StageResult{Repository: fork, Branch: branch, CommitSHA: strings.TrimSpace(sha)}, nil
}

func (s GitHubStager) run(ctx context.Context, directory, name string, arguments ...string) (string, error) {
	if s.command != nil {
		return s.command(ctx, directory, name, arguments...)
	}

	return outputIn(ctx, directory, name, arguments...)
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
		return "", errChangedTargetBranch
	}

	stagingSHA, err := output(ctx, "gh", "api", "repos/"+input.StagingRepository+"/git/ref/heads/"+input.Branch, "--jq", ".object.sha")
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(stagingSHA) != input.StagingCommitSHA {
		return "", errChangedStagingBranch
	}

	owner, _, _ := strings.Cut(input.StagingRepository, "/")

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
		return "", errInvalidRepository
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
