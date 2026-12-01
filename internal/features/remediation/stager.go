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

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/github"
)

var (
	errMissingForkOwner       = errors.New("staging fork owner is required")
	errIncompleteStagingInput = errors.New("staging workspace, patch, base SHA, validated tree, and commit plan are required")
	errNoRepositoryChanges    = errors.New("agent remediation produced no repository changes")
	errInvalidStagingRef      = errors.New("unexpected staging branch reference")
	errWrongStagingFork       = errors.New("staging repository is not a fork of the target")
	errStagingTreeMismatch    = errors.New("staging branch does not match validated tree and base")
	errStagingPlanMismatch    = errors.New("staging branch does not match commit plan")
	errChangedTargetBranch    = errors.New("target default branch changed after remediation approval was prepared")
	errInvalidRepository      = errors.New("repository must be owner/name")
)

// StageInput identifies validated local changes that may be pushed to an operator-owned fork.
type StageInput struct {
	Repository      string
	PatchPath       string
	FindingID       string
	Commits         []agent.Commit
	BaseSHA         string
	ExpectedTreeSHA string
	BeforeWrite     func(context.Context) error
}

// StageResult binds a fork commit without opening a pull request.
type StageResult struct {
	Repository string
	Branch     string
	CommitSHA  string
}

// GitHubStager uses the authenticated gh and git clients in the trusted staging job.
type GitHubStager struct {
	Owner         string
	WorkspaceRoot string
	command       func(context.Context, string, string, ...string) (string, error)
}

// Stage commits local changes and pushes them to an owner-specific fork without creating a PR.
func (s GitHubStager) Stage(ctx context.Context, input StageInput) (StageResult, error) {
	if s.WorkspaceRoot == "" || input.PatchPath == "" || input.BaseSHA == "" || input.ExpectedTreeSHA == "" || len(input.Commits) == 0 {
		return StageResult{}, errIncompleteStagingInput
	}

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

	name, err := repositoryName(input.Repository)
	if err != nil {
		return StageResult{}, err
	}

	if strings.TrimSpace(s.Owner) == "" {
		return StageResult{}, errMissingForkOwner
	}

	mkdirAllErr := os.MkdirAll(s.WorkspaceRoot, 0o750)
	if mkdirAllErr != nil {
		return StageResult{}, fmt.Errorf("create staging root: %w", mkdirAllErr)
	}

	workspace, err := os.MkdirTemp(s.WorkspaceRoot, "stage-")
	if err != nil {
		return StageResult{}, fmt.Errorf("create isolated staging checkout: %w", err)
	}

	// Only this invocation's private checkout is disposable. Cleanup is best effort:
	// a removal failure must not reclassify a successfully published commit.
	defer func() { _ = os.RemoveAll(workspace) }()

	if err := s.prepareStagingCheckout(ctx, workspace, input); err != nil {
		return StageResult{}, err
	}

	fork := s.Owner + "/" + name

	tree, err := s.run(ctx, workspace, "git", "write-tree")
	if err != nil {
		return StageResult{}, err
	}

	tree = strings.TrimSpace(tree)
	if input.ExpectedTreeSHA != tree {
		return StageResult{}, errStagingTreeMismatch
	}

	plan, err := json.Marshal(input.Commits)
	if err != nil {
		return StageResult{}, fmt.Errorf("encode commit plan: %w", err)
	}

	identityInput := input.Repository + "\x00" + input.BaseSHA + "\x00" + tree + "\x00" + string(plan)

	identity := sha256.Sum256([]byte(identityInput))
	branch := "maintenance/" + safeBranch(input.FindingID) + fmt.Sprintf("-%x", identity[:8])

	commands := [][]string{
		{"config", "user.name", "clwsgruk"},
		{"config", "user.email", "clwsgruk@agentmail.to"},
		{"checkout", "-B", branch},
	}
	for _, arguments := range commands {
		_, configureErr := s.run(ctx, workspace, "git", arguments...)
		if configureErr != nil {
			return StageResult{}, configureErr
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

	_, baseSHA, err := s.currentBase(ctx, input.Repository)
	if err != nil {
		return StageResult{}, err
	}

	if baseSHA != input.BaseSHA {
		return StageResult{}, errChangedTargetBranch
	}

	if input.BeforeWrite != nil {
		if err := input.BeforeWrite(ctx); err != nil {
			return StageResult{}, err
		}
	}

	if err := s.ensureStagingFork(ctx, input.Repository, fork, input.BeforeWrite); err != nil {
		return StageResult{}, err
	}

	parent, err := s.run(ctx, "", "gh", "api", "repos/"+fork, "--jq", ".parent.full_name")
	if err != nil {
		return StageResult{}, fmt.Errorf("verify target fork's parent: %w", err)
	}

	if strings.TrimSpace(parent) != input.Repository {
		return StageResult{}, errWrongStagingFork
	}

	remote := "https://github.com/" + fork + ".git"

	_, remoteErr := s.run(ctx, workspace, "git", "remote", "add", "maintenance-fork", remote)
	if remoteErr != nil {
		return StageResult{}, remoteErr
	}

	sha, err := s.run(ctx, workspace, "git", "rev-parse", "HEAD")
	if err != nil {
		return StageResult{}, err
	}

	existingSHA, exists, err := s.existingStagingCommit(ctx, workspace, input.BaseSHA, branch, tree)
	if err != nil {
		return StageResult{}, err
	}

	if exists {
		return StageResult{Repository: fork, Branch: branch, CommitSHA: existingSHA}, nil
	}

	if input.BeforeWrite != nil {
		if err := input.BeforeWrite(ctx); err != nil {
			return StageResult{}, err
		}
	}

	// An explicit empty lease only permits creation; a concurrent branch update fails closed.
	_, pushErr := s.run(ctx, workspace, "git", "push", "--force-with-lease=refs/heads/"+branch+":", "maintenance-fork", "HEAD:refs/heads/"+branch)
	if pushErr != nil {
		recovered, exists, inspectErr := s.existingStagingCommit(ctx, workspace, input.BaseSHA, branch, tree)
		if inspectErr != nil || !exists {
			return StageResult{}, errors.Join(pushErr, inspectErr)
		}

		return StageResult{Repository: fork, Branch: branch, CommitSHA: recovered}, nil
	}

	return StageResult{Repository: fork, Branch: branch, CommitSHA: strings.TrimSpace(sha)}, nil
}

func (s GitHubStager) run(ctx context.Context, directory, name string, arguments ...string) (string, error) {
	if s.command != nil {
		return s.command(ctx, directory, name, arguments...)
	}

	return outputIn(ctx, directory, name, arguments...)
}

func (s GitHubStager) currentBase(ctx context.Context, repository string) (string, string, error) {
	cli := github.RepositoryCLI{Run: func(ctx context.Context, arguments ...string) (string, error) {
		return s.run(ctx, "", "gh", arguments...)
	}}

	return cli.DefaultHead(ctx, repository)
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

// repositoryVariables redirect git to another repository, index or object
// store. Values inherited from an enclosing git process, such as a hook, must
// not reach staging commands. Credential, identity and configuration
// variables are kept, because trusted staging relies on gh auth setup-git.
var repositoryVariables = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR":                   true,
	"GIT_PREFIX":                       true,
	"GIT_NAMESPACE":                    true,
}

func commandEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment))

	for _, value := range environment {
		name, _, _ := strings.Cut(value, "=")
		if !repositoryVariables[name] {
			result = append(result, value)
		}
	}

	return result
}

func outputIn(ctx context.Context, directory, name string, arguments ...string) (string, error) {
	return outputWithEnvironment(ctx, commandEnvironment(os.Environ()), directory, name, arguments...)
}

func outputWithEnvironment(ctx context.Context, environment []string, directory, name string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, name, arguments...)
	command.Env = environment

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
