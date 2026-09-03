package runner

import (
	"context"
	"time"
)

// ValidationClient adapts Client to validation.CommandRunner.
type ValidationClient struct{ Client *Client }

// Run executes one whitelisted validation command.
func (c ValidationClient) Run(ctx context.Context, name string, arguments []string, directory, logPath string) (int, time.Duration, error) {
	return c.Client.RunCommand(ctx, name, arguments, directory, logPath)
}
