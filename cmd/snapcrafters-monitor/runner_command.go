package main

import (
	"os/signal"
	"syscall"

	"github.com/clwsgruk/snapcrafters-monitor/internal/runner"
	"github.com/spf13/cobra"
)

func (t *commandTree) runnerCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "runner",
		Short: "Run the rootless agent and snap-validation worker",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(command.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return runner.Serve(ctx, runner.ServerConfig{Socket: t.runnerPath(t.settings.RunnerSocket), Root: t.runnerPath(t.settings.RunnerRoot), Profiles: t.settings.AgentProfiles})
		},
	}
}
