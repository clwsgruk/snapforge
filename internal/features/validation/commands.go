package validation

import (
	"context"
	"time"
)

// CommandRunner executes validation commands on the dedicated worker.
// Run uses the supplied working directory and writes captured output to LogPath.
// A completed process returns its exit code and a nil error, including nonzero
// exits that reject the proposed change. Transport, filesystem and cancellation
// failures return an error; callers preserve that operational cause instead of
// converting it into a Failure. Implementations must respect context cancellation.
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
