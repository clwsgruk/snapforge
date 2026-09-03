package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/action"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/classification"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/collection"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/decision"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

type SnapshotStore interface {
	SaveSnapshot(context.Context, snapshot.Snapshot) (string, error)
}

type GitHub interface {
	collection.Gateway
	action.GitHubWriter
}

type Config struct {
	StateDir, TokenatorRepository, TokenatorPath string
	Model, Agent, AgentHome, Launcher            string
	Interval                                     time.Duration
	ClassifierTimeout                            time.Duration
	WriteActions                                 bool
	RunsPerRepository, WorkflowRunsPerWorkflow   int
	FailedLogLines, FailedAnnotationLimit        int
	RepositoryConcurrency                        int
}

type Status struct {
	Running      bool   `json:"running"`
	LastStarted  string `json:"last_started,omitempty"`
	LastFinished string `json:"last_finished,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	LastSnapshot string `json:"last_snapshot,omitempty"`
}

type Service struct {
	config    Config
	store     SnapshotStore
	collector *collection.Service
	github    action.GitHubWriter
	logger    *slog.Logger
	metrics   *telemetry.Metrics
	mutex     sync.Mutex
	status    Status
}

func New(config Config, store SnapshotStore, gateway GitHub, logger *slog.Logger, metricSets ...*telemetry.Metrics) *Service {
	service := &Service{config: config, store: store, collector: collection.New(gateway), github: gateway, logger: logger}
	if len(metricSets) > 0 {
		service.metrics = metricSets[0]
	}
	return service
}

func (service *Service) Status() Status {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return service.status
}

func (service *Service) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.runAndLog(ctx)
		ticker := time.NewTicker(service.config.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				service.runAndLog(ctx)
			}
		}
	}()
	return done
}

func (service *Service) runAndLog(ctx context.Context) {
	if err := service.RunOnce(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		service.logger.Error("monitor cycle failed", "error", err)
	}
}

func (service *Service) RunOnce(ctx context.Context) error {
	service.mutex.Lock()
	if service.status.Running {
		service.mutex.Unlock()
		return errors.New("monitor cycle already running")
	}
	service.status.Running = true
	service.status.LastStarted = time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	service.mutex.Unlock()
	cycleStarted := time.Now()
	service.metrics.CycleStarted()
	var cycleError error
	var cycleStats telemetry.SnapshotStats
	defer func() {
		service.mutex.Lock()
		service.status.Running = false
		service.status.LastFinished = time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
		if cycleError != nil {
			service.status.LastError = cycleError.Error()
		} else {
			service.status.LastError = ""
		}
		service.mutex.Unlock()
		result := "success"
		if errors.Is(cycleError, context.Canceled) || errors.Is(cycleError, context.DeadlineExceeded) {
			result = "canceled"
		} else if cycleError != nil {
			result = "error"
		}
		service.metrics.CycleFinished(cycleStarted, result, cycleStats)
	}()
	observationPath, err := service.collector.Collect(ctx, service.collectorOptions(!service.config.WriteActions))
	if err != nil {
		cycleError = fmt.Errorf("collect: %w", err)
		return cycleError
	}
	classified, err := classification.Run(ctx, classification.Options{ObservationPath: observationPath, StateDir: service.config.StateDir, Model: service.config.Model, Agent: service.config.Agent, AgentHome: service.config.AgentHome, Launcher: service.config.Launcher, Timeout: service.config.ClassifierTimeout, ReuseCache: true})
	if err != nil {
		cycleError = fmt.Errorf("classify: %w", err)
		return cycleError
	}
	classificationPaths := append(append([]string{}, classified.Written...), classified.Reused...)
	actionRecords := []map[string]any{}
	wroteAction := false
	for _, path := range classificationPaths {
		if ctx.Err() != nil {
			cycleError = ctx.Err()
			return cycleError
		}
		planned, planErr := decision.DecideFile(path, service.config.StateDir, true)
		if planErr != nil {
			cycleError = fmt.Errorf("decide %s: %w", filepath.Base(path), planErr)
			return cycleError
		}
		mode := action.DryRun
		if service.config.WriteActions && isWorkflowWrite(planned.Plan["action"]) {
			mode = action.WriteActions
		}
		executed, actErr := action.Execute(ctx, planned.Plan, service.config.StateDir, mode, service.github)
		if actErr != nil {
			cycleError = fmt.Errorf("act %s: %w", filepath.Base(path), actErr)
			return cycleError
		}
		actionRecords = append(actionRecords, executed.Record)
		wroteAction = wroteAction || executed.Record["status"] == "succeeded"
	}
	if wroteAction {
		refreshed, refreshErr := service.collector.Collect(ctx, service.collectorOptions(false))
		if refreshErr != nil {
			cycleError = fmt.Errorf("post-action collect: %w", refreshErr)
			return cycleError
		}
		observationPath = refreshed
	}
	snapshot, err := assembleSnapshot(observationPath, classificationPaths, actionRecords)
	if err != nil {
		cycleError = err
		return cycleError
	}
	cycleStats = snapshotStats(snapshot)
	path, err := service.store.SaveSnapshot(ctx, snapshot)
	if err != nil {
		cycleError = fmt.Errorf("save snapshot: %w", err)
		return cycleError
	}
	service.mutex.Lock()
	service.status.LastSnapshot = path
	service.mutex.Unlock()
	service.logger.Info("monitor cycle complete", "snapshot", path, "classifications", len(classificationPaths), "actions", len(actionRecords))
	return nil
}

func snapshotStats(snapshot snapshot.Snapshot) telemetry.SnapshotStats {
	collectedAt, _ := snapshot.CollectedTime()
	needsReview := len(snapshot.ConfigErrors)
	for _, item := range snapshot.Classifications {
		if item.NeedsHuman {
			needsReview++
		}
	}
	return telemetry.SnapshotStats{
		CollectedAt: collectedAt, Repositories: len(snapshot.Repositories), FailedRuns: len(snapshot.FailedRuns),
		InProgressRuns: len(snapshot.InProgressRuns), Classifications: len(snapshot.Classifications),
		Actions: len(snapshot.Actions), NeedsReview: needsReview,
	}
}

func (service *Service) collectorOptions(dryRun bool) collection.Options {
	return collection.Options{
		StateDir: service.config.StateDir, TokenatorRepository: service.config.TokenatorRepository,
		TokenatorPath: service.config.TokenatorPath, FailedLogLines: service.config.FailedLogLines,
		FailedAnnotationLimit: service.config.FailedAnnotationLimit, RunsPerRepository: service.config.RunsPerRepository,
		WorkflowRunsPerWorkflow: service.config.WorkflowRunsPerWorkflow, RepositoryConcurrency: service.config.RepositoryConcurrency,
		DryRun: dryRun,
	}
}

func assembleSnapshot(observationPath string, classificationPaths []string, actionRecords []map[string]any) (snapshot.Snapshot, error) {
	data, err := os.ReadFile(observationPath)
	if err != nil {
		return snapshot.Snapshot{}, err
	}
	var observation snapshot.Observation
	if err := json.Unmarshal(data, &observation); err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("decode observation: %w", err)
	}
	if observation.CollectedAt == "" || observation.RepositorySource == "" {
		return snapshot.Snapshot{}, errors.New("observation is missing collected_at or repository_source")
	}
	result := snapshot.EmptySnapshot()
	result.CollectedAt = observation.CollectedAt
	result.RepositorySource = observation.RepositorySource
	result.Repositories = observation.Repositories
	result.FailedRuns = observation.FailedRuns
	result.InProgressRuns = observation.InProgressRuns
	result.WorkflowFilenameDrift = observation.WorkflowFilenameDrift
	result.PullRequests = observation.PullRequests
	result.TestingIssues = observation.TestingIssues
	result.ConfigErrors = observation.ConfigErrors
	for _, workflow := range observation.Workflows {
		if len(workflow.State) >= len("disabled") && workflow.State[:len("disabled")] == "disabled" {
			result.DisabledWorkflows = append(result.DisabledWorkflows, workflow)
		}
	}
	for _, path := range classificationPaths {
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			return snapshot.Snapshot{}, fmt.Errorf("read classification %s: %w", filepath.Base(path), readErr)
		}
		var item snapshot.Classification
		if err := json.Unmarshal(contents, &item); err != nil {
			return snapshot.Snapshot{}, fmt.Errorf("decode classification %s: %w", filepath.Base(path), err)
		}
		result.Classifications = append(result.Classifications, item)
	}
	for _, record := range actionRecords {
		contents, err := json.Marshal(record)
		if err != nil {
			return snapshot.Snapshot{}, fmt.Errorf("encode action record: %w", err)
		}
		var item snapshot.Action
		if err := json.Unmarshal(contents, &item); err != nil {
			return snapshot.Snapshot{}, fmt.Errorf("decode action record: %w", err)
		}
		result.Actions = append(result.Actions, item)
	}
	sort.Slice(result.Classifications, func(i, j int) bool {
		return result.Classifications[i].Repository+result.Classifications[i].RunURL < result.Classifications[j].Repository+result.Classifications[j].RunURL
	})
	return result, nil
}

func isWorkflowWrite(value any) bool {
	action := fmt.Sprint(value)
	return action == "rerun" || action == "enable-workflow" || action == "comment-testing-issue"
}
