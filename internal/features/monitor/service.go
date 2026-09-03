// Package monitor orchestrates collection, classification, decision, and action cycles.
package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/action"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/classification"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/collection"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/decision"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

// SnapshotStore persists completed monitor snapshots.
type SnapshotStore interface {
	SaveSnapshot(context.Context, snapshot.Snapshot) (string, error)
}

// GitHub combines the read and write operations required by a monitor cycle.
type GitHub interface {
	collection.Gateway
	action.GitHubWriter
}

// Config configures monitor scheduling and pipeline behavior.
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

// Status describes the current and most recent monitor cycle.
type Status struct {
	Running      bool   `json:"running"`
	LastStarted  string `json:"last_started,omitempty"`
	LastFinished string `json:"last_finished,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	LastSnapshot string `json:"last_snapshot,omitempty"`
}

// Service runs the monitor pipeline and tracks its status.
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

// New returns a monitor service with the supplied dependencies.
func New(config Config, store SnapshotStore, gateway GitHub, logger *slog.Logger, metricSets ...*telemetry.Metrics) *Service {
	s := &Service{config: config, store: store, collector: collection.New(gateway), github: gateway, logger: logger}
	if len(metricSets) > 0 {
		s.metrics = metricSets[0]
	}
	return s
}

// Status returns a concurrency-safe copy of the current monitor status.
func (s *Service) Status() Status {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.status
}

// Start runs monitor cycles until ctx is canceled and returns a completion channel.
func (s *Service) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runAndLog(ctx)
		ticker := time.NewTicker(s.config.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runAndLog(ctx)
			}
		}
	}()
	return done
}

func (s *Service) runAndLog(ctx context.Context) {
	if err := s.RunOnce(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		s.logger.Error("monitor cycle failed", "error", err)
	}
}

// RunOnce executes one complete monitor cycle.
func (s *Service) RunOnce(ctx context.Context) error {
	s.mutex.Lock()
	if s.status.Running {
		s.mutex.Unlock()
		return errors.New("monitor cycle already running")
	}
	s.status.Running = true
	s.status.LastStarted = time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	s.mutex.Unlock()
	cycleStarted := time.Now()
	s.metrics.CycleStarted()
	var cycleError error
	var cycleStats telemetry.SnapshotStats
	defer func() {
		s.mutex.Lock()
		s.status.Running = false
		s.status.LastFinished = time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
		if cycleError != nil {
			s.status.LastError = cycleError.Error()
		} else {
			s.status.LastError = ""
		}
		s.mutex.Unlock()
		result := "success"
		if errors.Is(cycleError, context.Canceled) || errors.Is(cycleError, context.DeadlineExceeded) {
			result = "canceled"
		} else if cycleError != nil {
			result = "error"
		}
		s.metrics.CycleFinished(cycleStarted, result, cycleStats)
	}()
	observationPath, err := s.collector.Collect(ctx, s.collectorOptions(!s.config.WriteActions))
	if err != nil {
		cycleError = fmt.Errorf("collect: %w", err)
		return cycleError
	}
	classified, err := classification.Run(ctx, classification.Options{ObservationPath: observationPath, StateDir: s.config.StateDir, Model: s.config.Model, Agent: s.config.Agent, AgentHome: s.config.AgentHome, Launcher: s.config.Launcher, Timeout: s.config.ClassifierTimeout, ReuseCache: true})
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
		planned, planErr := decision.DecideFile(path, s.config.StateDir, true)
		if planErr != nil {
			cycleError = fmt.Errorf("decide %s: %w", filepath.Base(path), planErr)
			return cycleError
		}
		mode := action.DryRun
		if s.config.WriteActions && isWorkflowWrite(planned.Plan["action"]) {
			mode = action.WriteActions
		}
		executed, actErr := action.Execute(ctx, planned.Plan, s.config.StateDir, mode, s.github)
		if actErr != nil {
			cycleError = fmt.Errorf("act %s: %w", filepath.Base(path), actErr)
			return cycleError
		}
		actionRecords = append(actionRecords, executed.Record)
		wroteAction = wroteAction || executed.Record["status"] == "succeeded"
	}
	if wroteAction {
		refreshed, refreshErr := s.collector.Collect(ctx, s.collectorOptions(false))
		if refreshErr != nil {
			cycleError = fmt.Errorf("post-action collect: %w", refreshErr)
			return cycleError
		}
		observationPath = refreshed
	}
	snapshot, err := assembleSnapshot(ctx, s.config.StateDir, observationPath, classificationPaths, actionRecords)
	if err != nil {
		cycleError = err
		return cycleError
	}
	cycleStats = snapshotStats(snapshot)
	path, err := s.store.SaveSnapshot(ctx, snapshot)
	if err != nil {
		cycleError = fmt.Errorf("save snapshot: %w", err)
		return cycleError
	}
	s.mutex.Lock()
	s.status.LastSnapshot = path
	s.mutex.Unlock()
	s.logger.Info("monitor cycle complete", "snapshot", path, "classifications", len(classificationPaths), "actions", len(actionRecords))
	return nil
}

func snapshotStats(snapshot snapshot.Snapshot) telemetry.SnapshotStats {
	collectedAt, err := snapshot.CollectedTime()
	if err != nil {
		collectedAt = time.Time{}
	}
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

func (s *Service) collectorOptions(dryRun bool) collection.Options {
	return collection.Options{
		StateDir: s.config.StateDir, TokenatorRepository: s.config.TokenatorRepository,
		TokenatorPath: s.config.TokenatorPath, FailedLogLines: s.config.FailedLogLines,
		FailedAnnotationLimit: s.config.FailedAnnotationLimit, RunsPerRepository: s.config.RunsPerRepository,
		WorkflowRunsPerWorkflow: s.config.WorkflowRunsPerWorkflow, RepositoryConcurrency: s.config.RepositoryConcurrency,
		DryRun: dryRun,
	}
}

func assembleSnapshot(ctx context.Context, stateDir, observationPath string, classificationPaths []string, actionRecords []map[string]any) (snapshot.Snapshot, error) {
	store, err := state.New(stateDir)
	if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("open state store: %w", err)
	}
	defer func() { _ = store.Close() }() // All required documents are decoded before return.
	var observation snapshot.Observation
	if err := store.ReadDocument(ctx, observationPath, &observation); err != nil {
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
		var item snapshot.Classification
		if err := store.ReadDocument(ctx, path, &item); err != nil {
			return snapshot.Snapshot{}, fmt.Errorf("decode classification %s: %w", path, err)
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
