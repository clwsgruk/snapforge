package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	monitorapp "github.com/clwsgruk/snapcrafters-monitor/internal/features/monitor"
	"github.com/clwsgruk/snapcrafters-monitor/internal/github"
	web "github.com/clwsgruk/snapcrafters-monitor/internal/httpserver"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
	"github.com/spf13/cobra"
)

func (tree *commandTree) healthcheckCommand() *cobra.Command {
	var url string
	command := &cobra.Command{
		Use:   "healthcheck",
		Short: "Check the local HTTP health endpoint",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			target := choose(command, "url", url, tree.settings.HealthURL)
			client := &http.Client{Timeout: 5 * time.Second}
			request, err := http.NewRequestWithContext(command.Context(), http.MethodGet, target, nil)
			if err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			response, err := client.Do(request)
			if err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != http.StatusOK {
				return fmt.Errorf("healthcheck: unexpected HTTP status %s", response.Status)
			}
			return nil
		},
	}
	command.Flags().StringVar(&url, "url", "", "health endpoint URL")
	return command
}

func (tree *commandTree) serveCommand() *cobra.Command {
	var listen string
	var scheduler bool
	var interval time.Duration
	command := &cobra.Command{
		Use:   "serve",
		Short: "Run the standalone HTTP service and optional scheduler",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			listenAddress := choose(command, "listen", listen, tree.settings.Listen)
			schedulerEnabled := choose(command, "scheduler", scheduler, tree.settings.SchedulerEnabled)
			monitorInterval := choose(command, "interval", interval, tree.settings.Interval)
			if listenAddress == "" {
				return usageError("serve: listen must not be empty")
			}
			if monitorInterval <= 0 {
				return usageError("serve: interval must be positive")
			}
			store, err := state.New(tree.stateDir())
			if err != nil {
				return fmt.Errorf("initialise state store: %w", err)
			}
			ctx, stop := signal.NotifyContext(command.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			metrics := telemetry.New()
			github, err := github.New(metrics)
			if err != nil {
				return err
			}
			monitorService := tree.monitorService(store, github, monitorInterval, tree.settings.WriteActions, metrics)
			var schedulerDone <-chan struct{}
			if schedulerEnabled {
				schedulerDone = monitorService.Start(ctx)
			}
			server := &http.Server{
				Addr: listenAddress, Handler: web.NewHandler(dashboard.NewService(store), monitorService, slog.Default(), metrics),
				ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
				WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			}
			listener, err := net.Listen("tcp", server.Addr)
			if err != nil {
				stop()
				_ = waitForScheduler(schedulerDone, 10*time.Second)
				return err
			}
			slog.Info("starting Snapcrafters monitor", "address", listener.Addr().String(), "state_dir", store.Root())
			err = serveUntilCanceled(ctx, server, listener, 10*time.Second)
			stop()
			schedulerErr := waitForScheduler(schedulerDone, 10*time.Second)
			return errors.Join(err, schedulerErr)
		},
	}
	command.Flags().StringVar(&listen, "listen", "", "HTTP listen address")
	command.Flags().BoolVar(&scheduler, "scheduler", false, "run the monitor scheduler")
	command.Flags().DurationVar(&interval, "interval", 0, "monitor interval")
	return command
}

func waitForScheduler(done <-chan struct{}, timeout time.Duration) error {
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return errors.New("monitor scheduler did not stop before shutdown deadline")
	}
}

func (tree *commandTree) runCommand() *cobra.Command {
	var writeActions bool
	command := &cobra.Command{
		Use:   "run",
		Short: "Run one collect, classify, decide, act, and snapshot cycle",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			store, err := state.New(tree.stateDir())
			if err != nil {
				return err
			}
			writes := choose(command, "write-actions", writeActions, tree.settings.WriteActions)
			github, err := github.New()
			if err != nil {
				return err
			}
			return tree.monitorService(store, github, tree.settings.Interval, writes).RunOnce(command.Context())
		},
	}
	command.Flags().BoolVar(&writeActions, "write-actions", false, "execute guarded workflow actions")
	return command
}

func (tree *commandTree) monitorService(store *state.Store, github monitorapp.GitHub, interval time.Duration, writes bool, metricSets ...*telemetry.Metrics) *monitorapp.Service {
	return monitorapp.New(monitorapp.Config{
		StateDir: tree.stateDir(), TokenatorRepository: tree.settings.TokenatorRepository,
		TokenatorPath: tree.settings.TokenatorPath, Model: tree.settings.Model,
		Agent: tree.settings.Agent, AgentHome: tree.settings.AgentHome, Launcher: tree.settings.Launcher,
		Interval: interval, ClassifierTimeout: tree.settings.ClassifierTimeout,
		WriteActions: writes, RunsPerRepository: tree.settings.RunsPerRepository,
		WorkflowRunsPerWorkflow: tree.settings.WorkflowRunsPerWorkflow,
		RepositoryConcurrency:   tree.settings.RepositoryConcurrency,
		FailedLogLines:          tree.settings.FailedLogLines, FailedAnnotationLimit: tree.settings.FailedAnnotationLimit,
	}, store, github, slog.Default(), metricSets...)
}

func serveUntilCanceled(ctx context.Context, server *http.Server, listener net.Listener, shutdownTimeout time.Duration) error {
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(listener) }()
	select {
	case err := <-serveResult:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownContext)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}
	serveErr := <-serveResult
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(shutdownErr, serveErr)
}
