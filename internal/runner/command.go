package runner

import (
	"context"
	"fmt"
	"os/exec"
)

func run(ctx context.Context, name string, arguments ...string) error {
	if output, err := exec.CommandContext(ctx, name, arguments...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func runIn(ctx context.Context, directory, name string, arguments ...string) error {
	command := exec.CommandContext(ctx, name, arguments...)
	command.Dir = directory
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func runGitIn(ctx context.Context, directory string, arguments ...string) error {
	return runIn(ctx, directory, "git", gitArguments(directory, arguments...)...)
}

func gitArguments(directory string, arguments ...string) []string {
	return append([]string{"-c", "safe.directory=" + directory}, arguments...)
}
