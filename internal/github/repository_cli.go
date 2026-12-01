package github

import (
	"context"
	"fmt"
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
