package github

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// RepositoryCLI runs authenticated gh commands. Callers choose the credential
// environment before invoking it.
type RepositoryCLI struct {
	Run func(context.Context, ...string) (string, error)
}

// Command runs gh with the supplied arguments.
func (c RepositoryCLI) Command(ctx context.Context, arguments ...string) (string, error) {
	if c.Run != nil {
		return c.Run(ctx, arguments...)
	}

	command := exec.CommandContext(ctx, "gh", arguments...)
	command.Env = CommandEnvironment(os.Environ())

	data, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("gh %s: %w: %s", strings.Join(arguments, " "), err, strings.TrimSpace(string(data)))
	}

	return string(data), nil
}

// DefaultHead returns the default branch and its current commit.
func (c RepositoryCLI) DefaultHead(ctx context.Context, repository string) (string, string, error) {
	branch, err := c.Command(ctx, "repo", "view", repository, "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name")
	if err != nil {
		return "", "", err
	}

	branch = strings.TrimSpace(branch)
	sha, err := c.BranchHead(ctx, repository, branch)

	return branch, sha, err
}

// BranchHead returns the current commit of the exact repository branch.
func (c RepositoryCLI) BranchHead(ctx context.Context, repository, branch string) (string, error) {
	sha, err := c.Command(ctx, "api", "repos/"+repository+"/git/ref/heads/"+branch, "--jq", ".object.sha")

	return strings.TrimSpace(sha), err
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

// CommandEnvironment removes Git variables that redirect repository operations.
func CommandEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment))

	for _, value := range environment {
		name, _, _ := strings.Cut(value, "=")
		if !repositoryVariables[name] {
			result = append(result, value)
		}
	}

	return result
}
