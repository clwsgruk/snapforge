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

func (t *commandTree) healthcheckCommand() *cobra.Command {
	var url string
	command := &cobra.Command{
		Use:   "healthcheck",
		Short: "Check the local HTTP health endpoint",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			target := choose(command, "url", url, t.settings.HealthURL)
			client := &http.Client{Timeout: 5 * time.Second}
			request, err := http.NewRequestWithContext(command.Context(), http.MethodGet, target, nil)
			if err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			response, err := client.Do(request)
			if err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			defer func() { _ = response.Body.Close() }() // No response body data is consumed or persisted.
			if response.StatusCode != http.StatusOK {
				return fmt.Errorf("healthcheck: unexpected HTTP status %s", response.Status)
			}
			return nil
		},
	}
	command.Flags().StringVar(&url, "url", "", "health endpoint URL")
	return command
}

func (t *commandTree) serveCommand() *cobra.Command {
	var listen string
	var scheduler bool
	var interval time.Duration
	command := &cobra.Command{
		Use:   "serve",
		Short: "Run the standalone HTTP service and optional scheduler",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			listenAddress := choose(command, "listen", listen, t.settings.Listen)
			schedulerEnabled := choose(command, "scheduler", scheduler, t.settings.SchedulerEnabled)
			monitorInterval := choose(command, "interval", interval, t.settings.Interval)
			if listenAddress == "" {
				return usageError("serve: listen must not be empty")
			}
			if monitorInterval <= 0 {
				return usageError("serve: interval must be positive")
			}
			store, err := state.New(t.stateDir())
			if err != nil {
				return fmt.Errorf("initialise state store: %w", err)
			}
			defer func() { _ = store.Close() }() // Shutdown has already completed before the command returns.
			ctx, stop := signal.NotifyContext(command.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			metrics := telemetry.New()
			github, err := github.New(metrics)
			if err != nil {
				return err
			}
			monitorService := t.monitorService(store, github, monitorInterval, t.settings.WriteActions, metrics)
			var schedulerDone <-chan struct{}
			if schedulerEnabled {
				schedulerDone = monitorService.Start(ctx)
			}
			server := &http.Server{
				Addr: listenAddress, Handler: web.MustNewHandler(dashboard.NewService(store), monitorService, slog.Default(), metrics),
				ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
				WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			}
			listener, err := net.Listen("tcp", server.Addr)
			if err != nil {
				stop()
				return errors.Join(err, waitForScheduler(schedulerDone, 10*time.Second))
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

func (t *commandTree) runCommand() *cobra.Command {
	var writeActions bool
	command := &cobra.Command{
		Use:   "run",
		Short: "Run one collect, classify, decide, act, and snapshot cycle",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			store, err := state.New(t.stateDir())
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }() // The one-shot cycle completes before command return.
			writes := choose(command, "write-actions", writeActions, t.settings.WriteActions)
			github, err := github.New()
			if err != nil {
				return err
			}
			return t.monitorService(store, github, t.settings.Interval, writes).RunOnce(command.Context())
		},
	}
	command.Flags().BoolVar(&writeActions, "write-actions", false, "execute guarded workflow actions")
	return command
}

func (t *commandTree) monitorService(store *state.Store, github monitorapp.GitHub, interval time.Duration, writes bool, metricSets ...*telemetry.Metrics) *monitorapp.Service {
	return monitorapp.New(monitorapp.Config{
		StateDir: t.stateDir(), TokenatorRepository: t.settings.TokenatorRepository,
		TokenatorPath: t.settings.TokenatorPath, Model: t.settings.Model,
		Agent: t.settings.Agent, AgentHome: t.settings.AgentHome, Launcher: t.settings.Launcher,
		Interval: interval, ClassifierTimeout: t.settings.ClassifierTimeout,
		WriteActions: writes, RunsPerRepository: t.settings.RunsPerRepository,
		WorkflowRunsPerWorkflow: t.settings.WorkflowRunsPerWorkflow,
		RepositoryConcurrency:   t.settings.RepositoryConcurrency,
		FailedLogLines:          t.settings.FailedLogLines, FailedAnnotationLimit: t.settings.FailedAnnotationLimit,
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
