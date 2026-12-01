// The snapforge-dashboard command serves the local operator dashboard from
// the snapshot on the controller repository's data branch.
package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/dashboard"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func main() {
	os.Exit(commandExitCode())
}

func commandExitCode() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return executeCommand(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

func executeCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var level slog.LevelVar

	logger := newLogger(stderr, &level)
	command := newRootCommand(logger, &level)
	command.SetArgs(args)
	command.SetOut(stdout)
	command.SetErr(stderr)

	if err := command.ExecuteContext(ctx); err != nil {
		logger.ErrorContext(ctx, operation.Diagnostic(err.Error()))

		return 1
	}

	return 0
}

func newRootCommand(logger *slog.Logger, level *slog.LevelVar) *cobra.Command {
	var (
		configPath string
		quiet      bool
	)

	root := &cobra.Command{
		Use:           "snapforge-dashboard",
		Short:         "Serve the local Snapforge dashboard",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if quiet {
				level.Set(slog.LevelError)
			}

			cfg, err := dashboard.LoadConfig(configPath)
			if err != nil {
				return err
			}

			return dashboard.Run(command.Context(), cfg, logger)
		},
	}
	root.Flags().StringVar(&configPath, "config", "", "YAML configuration file (required)")
	root.Flags().BoolVar(&quiet, "quiet", false, "Log only errors to stderr")

	return root
}

func newLogger(output io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			if len(groups) == 0 && attr.Key == slog.TimeKey && attr.Value.Kind() == slog.KindTime {
				attr.Value = slog.StringValue(attr.Value.Time().UTC().Format(time.RFC3339))
			}

			return attr
		},
	}))
}
