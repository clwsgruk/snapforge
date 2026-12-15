package agent

import (
	"context"
	"fmt"
	"os/exec"
)

// RunGit runs a host Git subcommand with [GitEnvironment] and captures combined output.
func RunGit(ctx context.Context, directory, subcommand string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{subcommand}, arguments...)...)
	command.Dir = directory
	command.Env = GitEnvironment()

	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", subcommand, err, output)
	}

	return string(output), nil
}
