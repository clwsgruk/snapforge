// The snapforge-dashboard command serves the local operator dashboard from
// the snapshot on the controller repository's data branch.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/clwsgruk/snapforge/internal/dashboard"
	"github.com/spf13/cobra"
)

func main() {
	os.Exit(commandExitCode())
}

func commandExitCode() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	command := newRootCommand()
	command.SetArgs(os.Args[1:])

	err := command.ExecuteContext(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}

func newRootCommand() *cobra.Command {
	var configPath string

	root := &cobra.Command{
		Use:           "snapforge-dashboard",
		Short:         "Serve the local Snapforge dashboard",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			cfg, err := dashboard.LoadConfig(configPath)
			if err != nil {
				return err
			}

			return dashboard.Run(command.Context(), cfg)
		},
	}
	root.Flags().StringVar(&configPath, "config", "", "YAML configuration file (required)")

	return root
}
