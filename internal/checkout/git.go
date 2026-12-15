// Package checkout runs unauthenticated Git commands for agent checkouts and validation.
package checkout

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// Command builds a Git command with host credentials, helpers and global
// configuration disabled. Callers still validate local repository settings.
func Command(ctx context.Context, directory string, args ...string) *exec.Cmd {
	config := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null"}
	if directory != "" {
		config = append(config, "-c", "safe.directory="+directory)
	}

	cmd := exec.CommandContext(ctx, "git", append(config, args...)...)
	cmd.Dir = directory
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "HOME=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=https",
	}

	return cmd
}

// Run executes a Git subcommand and returns combined output.
func Run(ctx context.Context, directory, subcommand string, arguments ...string) (string, error) {
	output, err := Command(ctx, directory, append([]string{subcommand}, arguments...)...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", subcommand, err, output)
	}

	return string(output), nil
}
