package validation

import (
	"context"
	"time"
)

// CommandRunner runs in Command.Directory and captures output in Command.LogPath.
// A completed command returns its exit code and nil, even on rejection.
// Preserve transport, filesystem and context cancellation errors as operational failures.
type CommandRunner interface {
	Run(context.Context, Command) (int, time.Duration, error)
}

// Command identifies one validation command and the paths it may access.
type Command struct {
	Name      string
	Arguments []string
	Directory string
	LogPath   string
}

// runCommand records command evidence without classifying errors or changing
// validator status. Those decisions stay with the calling validation phase.
func runCommand(ctx context.Context, runner CommandRunner, name string, command Command) (CommandResult, error) {
	exit, duration, err := runner.Run(ctx, command)

	return CommandResult{
		Name:       name,
		ExitCode:   exit,
		DurationMS: duration.Milliseconds(),
		LogPath:    command.LogPath,
	}, err
}
