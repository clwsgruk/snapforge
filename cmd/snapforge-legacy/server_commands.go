package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/analytics"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	appconfiguration "github.com/clwsgruk/snapforge/internal/features/configuration"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/features/maintenance"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/github"
	web "github.com/clwsgruk/snapforge/internal/httpserver/legacy"
	"github.com/clwsgruk/snapforge/internal/runner"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
	"github.com/spf13/cobra"
)

var errUnhealthyStatus = errors.New("healthcheck: unexpected HTTP status")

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
				return fmt.Errorf("%w %s", errUnhealthyStatus, response.Status)
			}

			return nil
		},
	}
	command.Flags().StringVar(&url, "url", "", "health endpoint URL")

	return command
}

func (t *commandTree) serveCommand() *cobra.Command {
	var (
		listen                     string
		scheduler                  bool
		historyDays, retentionDays int
	)

	command := &cobra.Command{
		Use:   "serve",
		Short: "Run the dashboard and durable maintenance harness",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if historyDays < 0 || historyDays > 30 || retentionDays < 1 {
				return usageError("analytics history days must be 0–30 and retention days positive")
			}

			store, err := state.New(t.stateDir())
			if err != nil {
				return fmt.Errorf("initialise state store: %w", err)
			}

			defer func() { _ = store.Close() }() // Shutdown has already completed before the command returns.

			ctx, stop := signal.NotifyContext(command.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			configurationService, err := appconfiguration.New(ctx, store, t.settings.configuration())
			if err != nil {
				return fmt.Errorf("load configuration overrides: %w", err)
			}

			t.settings, err = t.settings.withConfiguration(configurationService.Effective())
			if err != nil {
				return fmt.Errorf("apply configuration overrides: %w", err)
			}

			saveConfigurationErr := store.SaveConfiguration(ctx, t.settings.configuration())
			if saveConfigurationErr != nil {
				return saveConfigurationErr
			}

			listenAddress := choose(command, "listen", listen, t.settings.Listen)
			schedulerEnabled := choose(command, "scheduler", scheduler, t.settings.SchedulerEnabled)

			if listenAddress == "" {
				return usageError("serve: listen must not be empty")
			}

			metrics := telemetry.New()
			telemetry.NewObservationCollector(metrics, observationMetricsSource{store: store})

			github, err := github.New(metrics)
			if err != nil {
				return err
			}

			artifactStore, err := artifact.New(filepath.Join(t.stateDir(), "artifacts"), store, artifact.DefaultCapacity)
			if err != nil {
				return err
			}

			engine, maintenanceService, err := t.maintenanceServiceWithActivity(ctx, store, github, artifactStore, configurationService, t.settings.WriteActions, telemetry.NewMaintenanceActivity(metrics))
			if err != nil {
				return err
			}

			maintenanceService.ConfigureAnalytics(historyDays, retentionDays)

			housekeepingContext, stopHousekeeping := context.WithCancel(ctx)

			housekeepingDone := make(chan struct{})
			go func() {
				defer close(housekeepingDone)

				maintenanceService.MaintainClassifierHistory(housekeepingContext)
			}()

			defer func() {
				stopHousekeeping()
				<-housekeepingDone
			}()

			launchErr := engine.Launch()
			if launchErr != nil {
				return launchErr
			}

			defer func() { _ = engine.Shutdown(10 * time.Second) }() // The command reports foreground server failures.

			if schedulerEnabled {
				applyScheduleErr := maintenanceService.ApplySchedule()
				if applyScheduleErr != nil {
					return fmt.Errorf("apply maintenance schedule: %w", applyScheduleErr)
				}
			} else {
				pauseScheduleErr := maintenanceService.PauseSchedule()
				if pauseScheduleErr != nil {
					return fmt.Errorf("pause maintenance schedule: %w", pauseScheduleErr)
				}
			}

			configurationService.SetRecoveryFailureHandler(maintenanceService.DisableWrites)
			configurationService.SetApplier(func(applyContext context.Context, values map[string]any) error {
				next, err := t.settings.withConfiguration(values)
				if err != nil {
					return err
				}

				updatePolicyErr := maintenanceService.UpdatePolicy(maintenancePolicy(next, next.WriteActions))
				if updatePolicyErr != nil {
					return updatePolicyErr
				}

				enabled := choose(command, "scheduler", scheduler, next.SchedulerEnabled)
				if enabled {
					err = maintenanceService.ApplySchedule()
				} else {
					err = maintenanceService.PauseSchedule()
				}

				if err != nil {
					return err
				}

				return store.SaveConfiguration(applyContext, values)
			})

			deliverDecisionsErr := maintenanceService.DeliverDecisions(ctx)
			if deliverDecisionsErr != nil {
				slog.Warn("decision outbox delivery will retry after the next dashboard decision", "error", deliverDecisionsErr)
			}

			approval, err := approvalConfig(t.settings)
			if err != nil {
				return err
			}

			server := &http.Server{
				Addr: listenAddress,
				Handler: web.MustNewControlHandler(web.ControlHandlerOptions{
					Dashboard: dashboard.New(store, maintenanceService), Monitor: maintenanceService,
					Analytics: analytics.New(store), Control: maintenanceService, Decisions: store, ActionEvents: store, Artifacts: artifactStore, Approval: approval, Logger: slog.Default(),
					Configuration: configurationService,
				}, metrics),
				ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
				WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			}

			listener, err := net.Listen("tcp", server.Addr)
			if err != nil {
				stop()

				return err
			}

			slog.Info("starting Snapforge", "address", listener.Addr().String(), "state_dir", store.Root())
			err = serveUntilCanceled(ctx, server, listener, 10*time.Second)

			stop()

			return errors.Join(err, engine.Shutdown(10*time.Second))
		},
	}
	command.Flags().StringVar(&listen, "listen", "", "HTTP listen address")
	command.Flags().BoolVar(&scheduler, "scheduler", false, "run the monitor scheduler")
	command.Flags().IntVar(&historyDays, "analytics-history-days", 7, "completed run creation window to inspect (0 disables, maximum 30 days)")
	command.Flags().IntVar(&retentionDays, "analytics-retention-days", 180, "days to retain expanded classifier input")

	return command
}

func (t *commandTree) runCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Enqueue one durable repository discovery",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			id, err := maintenance.EnqueueDiscovery(command.Context(), filepath.Join(t.stateDir(), "monitor.db"),
				fmt.Sprintf("manual-%d", time.Now().UTC().UnixNano()))
			if err != nil {
				return err
			}

			_, err = fmt.Fprintln(command.OutOrStdout(), id)

			return err
		},
	}
}

func (t *commandTree) retryExecutionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "retry-execution <execution-id>",
		Short: "Fork one failed durable execution for retry",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			id, err := execution.RetryFailed(command.Context(), filepath.Join(t.stateDir(), "monitor.db"), args[0])
			if err != nil {
				return err
			}

			_, err = fmt.Fprintln(command.OutOrStdout(), id)

			return err
		},
	}
}

func (t *commandTree) maintenanceServiceWithActivity(ctx context.Context, store *state.Store, gateway *github.Client, artifacts *artifact.Store, configuration *appconfiguration.Service, writes bool, activity maintenance.ActivityRecorder) (*execution.Engine, *maintenance.Service, error) {
	executorID, err := os.Hostname()
	if err != nil {
		return nil, nil, fmt.Errorf("resolve executor identity: %w", err)
	}

	engine, err := execution.New(ctx, execution.Config{DatabasePath: store.Path(), ApplicationVersion: maintenance.RuntimeVersion, ExecutorID: executorID, Logger: slog.Default()})
	if err != nil {
		return nil, nil, err
	}

	config := maintenancePolicy(t.settings, writes)

	client, err := runner.New(t.runnerPath(t.settings.RunnerSocket))
	if err != nil {
		return nil, nil, err
	}

	client = client.WithRuntimeOptions(profileOptions(t.settings, configuration))

	remediationConfigured := false

	for _, profile := range t.settings.AgentProfiles {
		if !slices.Contains(profile.Capabilities, agent.Classify) && !slices.Contains(profile.Capabilities, agent.Remediate) {
			continue
		}

		if config.AgentClassifier == nil && slices.Contains(profile.Capabilities, agent.Classify) {
			config.AgentClassifier = triage.AgentClassifier{
				Runner: client, Profile: profile,
				WorkspaceRoot: filepath.Join(t.runnerPath(t.settings.RunnerRoot), "workspaces"), OutputRoot: filepath.Join(t.runnerPath(t.settings.RunnerRoot), "outputs"),
			}
		}

		if remediationConfigured || !slices.Contains(profile.Capabilities, agent.Remediate) {
			continue
		}

		config.Remediators = remediation.Registry(remediation.AgentRemediator{
			Runner: client, Profile: profile,
			WorkspaceRoot: filepath.Join(t.runnerPath(t.settings.RunnerRoot), "workspaces"), OutputRoot: filepath.Join(t.runnerPath(t.settings.RunnerRoot), "outputs"),
		})
		checks := validationRunner{client: client}

		config.Validators, err = validation.New(validation.WorkflowValidator{Runner: checks}, validation.ArchitectureValidator{}, validation.SnapBuildValidator{Runner: checks}, validation.DesktopEntryValidator{Runner: checks})
		if err != nil {
			return nil, nil, err
		}

		config.Artifacts, config.Stager = artifacts, remediation.GitHubStager{Owner: "clwsgruk", WorkspaceRoot: filepath.Join(t.stateDir(), "staging")}
		remediationConfigured = true
	}

	service, err := maintenance.New(config, maintenance.Dependencies{
		Engine: engine, Store: store, Gateway: gateway, Logger: slog.Default(), Activity: activity, Cleaner: containerCleaner{client: client},
	})
	if err != nil {
		return nil, nil, err
	}

	return engine, service, nil
}

func maintenancePolicy(value settings, writes bool) maintenance.Config {
	return maintenance.Config{
		Collection: collection.Options{
			TokenatorRepository: value.TokenatorRepository, TokenatorPath: value.TokenatorPath,
			FailedLogLines: value.FailedLogLines, FailedAnnotationLimit: value.FailedAnnotationLimit,
			RunsPerRepository: value.RunsPerRepository, WorkflowRunsPerWorkflow: value.WorkflowRunsPerWorkflow,
			RepositoryConcurrency: value.RepositoryConcurrency, DryRun: !writes,
		},
		Schedule: value.MaintenanceSchedule, WritesEnabled: writes, NotificationUser: value.NotificationUser,
		ValidationArch: "amd64", ValidationTimeout: value.ValidationTimeout,
	}
}

type validationRunner struct{ client *runner.Client }

type containerCleaner struct{ client *runner.Client }

func (c containerCleaner) CleanupSnapcraftContainers(ctx context.Context, cutoff time.Time) (maintenance.CleanupResult, error) {
	result, err := c.client.CleanupSnapcraftContainers(ctx, cutoff)

	return maintenance.CleanupResult{Removed: result.Removed, Skipped: result.Skipped}, err
}

func (r validationRunner) CheckTools(ctx context.Context, names []string) error {
	return r.client.CheckTools(ctx, names)
}

func (r validationRunner) Run(ctx context.Context, command validation.Command) (int, time.Duration, error) {
	return r.client.RunCommand(ctx, runner.Command{
		Name: command.Name, Arguments: command.Arguments, Directory: command.Directory, LogPath: command.LogPath,
	})
}

func (t *commandTree) runnerPath(value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}

	return filepath.Join(t.stateDir(), value)
}

func approvalConfig(value settings) (web.ApprovalConfig, error) {
	prefixes := make([]netip.Prefix, 0, len(value.DashboardTrustedProxies))
	for _, configured := range value.DashboardTrustedProxies {
		prefix, err := netip.ParsePrefix(configured)
		if err != nil {
			return web.ApprovalConfig{}, fmt.Errorf("parse dashboard trusted proxy %q: %w", configured, err)
		}

		prefixes = append(prefixes, prefix)
	}

	return web.ApprovalConfig{Approver: value.DashboardApprover, IdentityHeader: value.DashboardIdentityHeader, DecisionCapability: value.DashboardDecisionCapability, TrustedProxies: prefixes}, nil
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
