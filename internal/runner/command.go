package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
)

func run(ctx context.Context, name string, arguments ...string) error {
	command := exec.CommandContext(ctx, name, arguments...)
	if name == "git" {
		command.Env = agent.GitEnvironment()
	}
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func runIn(ctx context.Context, directory, name string, arguments ...string) error {
	command := exec.CommandContext(ctx, name, arguments...)
	command.Dir = directory
	if name == "git" {
		command.Env = agent.GitEnvironment()
	}
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func runGitIn(ctx context.Context, directory string, arguments ...string) error {
	if _, err := os.Lstat(filepath.Join(directory, ".git")); err == nil {
		if err := agent.ValidateWorkspace(ctx, directory); err != nil {
			return err
		}
	}
	return runIn(ctx, directory, "git", gitArguments(directory, arguments...)...)
}

func gitArguments(directory string, arguments ...string) []string {
	return append([]string{"-c", "safe.directory=" + directory, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null"}, arguments...)
}
