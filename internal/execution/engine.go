// Package execution adapts DBOS durable workflows to the maintenance harness.
package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	_ "github.com/dbos-inc/dbos-transact-golang/dbos/driver/sqlite" // Register DBOS's pure-Go SQLite backend.
)

const (
	// ApplicationName is the stable DBOS application identity.
	ApplicationName = "snapcrafters-maintenance"
	// RepositoryAttribute is attached to every repository-scoped workflow.
	RepositoryAttribute = "repository"
	// KindAttribute identifies the harness execution kind independently of Go names.
	KindAttribute = "kind"
	// FindingAttribute links an execution to a stable finding when applicable.
	FindingAttribute = "finding_id"
)

// Config configures the embedded DBOS runtime.
type Config struct {
	DatabasePath       string
	ApplicationVersion string
	ExecutorID         string
	Logger             *slog.Logger
}

// Engine owns one DBOS context backed by the application SQLite database.
type Engine struct {
	context dbos.Context
	running atomic.Bool
}

// New returns an unlaunched durable execution engine.
func New(parent context.Context, config Config) (*Engine, error) {
	if strings.TrimSpace(config.DatabasePath) == "" {
		return nil, errors.New("DBOS database path is required")
	}
	databasePath, err := filepath.Abs(config.DatabasePath)
	if err != nil {
		return nil, fmt.Errorf("resolve DBOS database path: %w", err)
	}
	// Process shutdown is coordinated explicitly through Shutdown. Propagating the
	// signal context into DBOS would durably cancel workflows that are merely
	// waiting for a future executor or human decision.
	runtimeParent := context.WithoutCancel(parent)
	ctx, err := dbos.NewContext(runtimeParent, dbos.Config{
		AppName:            ApplicationName,
		ApplicationVersion: config.ApplicationVersion,
		DatabaseURL:        "sqlite:" + databasePath,
		ExecutorID:         config.ExecutorID,
		Logger:             config.Logger,
	})
	if err != nil {
		return nil, fmt.Errorf("initialise DBOS: %w", err)
	}
	return &Engine{context: ctx}, nil
}

// Context returns the context used to register and launch workflows.
func (e *Engine) Context() dbos.Context { return e.context }

// Launch migrates DBOS state, recovers interrupted workflows, and starts workers.
func (e *Engine) Launch() error {
	if err := dbos.Launch(e.context); err != nil {
		return fmt.Errorf("launch DBOS: %w", err)
	}
	e.running.Store(true)
	return nil
}

// Shutdown stops workers after allowing the supplied grace period.
func (e *Engine) Shutdown(timeout time.Duration) error {
	e.running.Store(false)
	if err := dbos.Shutdown(e.context, timeout); err != nil {
		return fmt.Errorf("shut down DBOS: %w", err)
	}
	return nil
}

// Running reports whether this process has launched the DBOS executor.
func (e *Engine) Running() bool { return e.running.Load() }

// Cancel requests durable cancellation of an execution and its children.
func (e *Engine) Cancel(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("execution ID is required")
	}
	if err := dbos.CancelWorkflow(e.context, id, dbos.WithCancelChildren()); err != nil {
		return fmt.Errorf("cancel execution %s: %w", id, err)
	}
	return nil
}

// List returns the harness-owned projection of recent DBOS workflows.
func (e *Engine) List(limit int) ([]Projection, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	workflows, err := dbos.ListWorkflows(e.context,
		dbos.WithFilterApplicationName(ApplicationName),
		dbos.WithFilterLimit(limit),
		dbos.WithFilterSortDesc(),
	)
	if err != nil {
		return nil, fmt.Errorf("list DBOS workflows: %w", err)
	}
	result := make([]Projection, 0, len(workflows))
	for _, workflow := range workflows {
		result = append(result, project(workflow))
	}
	return result, nil
}

// Projection is the stable execution shape exposed to the dashboard.
type Projection struct {
	ID           string    `json:"id"`
	ParentID     string    `json:"parent_id,omitempty"`
	Kind         string    `json:"kind"`
	Repository   string    `json:"repository"`
	FindingID    string    `json:"finding_id,omitempty"`
	Status       string    `json:"status"`
	Attempts     int       `json:"attempts"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	StartedAt    time.Time `json:"started_at,omitempty"`
	CompletedAt  time.Time `json:"completed_at,omitempty"`
	Error        string    `json:"error,omitempty"`
	Queue        string    `json:"queue,omitempty"`
	ScheduleName string    `json:"schedule_name,omitempty"`
}

// RuntimeStatus summarizes the durable executor without exposing DBOS internals.
type RuntimeStatus struct {
	Running      bool   `json:"running"`
	Engine       string `json:"engine,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	LastStarted  string `json:"last_started,omitempty"`
	LastFinished string `json:"last_finished,omitempty"`
	LastCycle    string `json:"last_cycle,omitempty"`
}

func project(workflow dbos.WorkflowStatus) Projection {
	status := "unknown"
	switch workflow.Status {
	case dbos.WorkflowStatusEnqueued:
		status = "queued"
	case dbos.WorkflowStatusDelayed:
		status = "retrying"
	case dbos.WorkflowStatusPending:
		status = "running"
	case dbos.WorkflowStatusSuccess:
		status = "succeeded"
	case dbos.WorkflowStatusError, dbos.WorkflowStatusMaxRecoveryAttemptsExceeded:
		status = "failed"
	case dbos.WorkflowStatusCancelled:
		status = "cancelled"
	}
	result := Projection{
		ID: workflow.ID, ParentID: workflow.ParentWorkflowID, Kind: attribute(workflow, KindAttribute),
		Repository: attribute(workflow, RepositoryAttribute), FindingID: attribute(workflow, FindingAttribute),
		Status: status, Attempts: workflow.Attempts, CreatedAt: workflow.CreatedAt, UpdatedAt: workflow.UpdatedAt,
		StartedAt: workflow.StartedAt, CompletedAt: workflow.CompletedAt, Queue: workflow.QueueName, ScheduleName: workflow.ScheduleName,
	}
	if result.Kind == "" {
		result.Kind = workflow.Name
	}
	if workflow.Error != nil {
		result.Error = workflow.Error.Error()
	}
	return result
}

func attribute(workflow dbos.WorkflowStatus, key string) string {
	if value, ok := workflow.Attributes[key].(string); ok {
		return value
	}
	return ""
}

// Attributes returns the mandatory metadata for one repository-scoped workflow.
func Attributes(repository, kind, findingID string) (map[string]any, error) {
	if strings.TrimSpace(repository) == "" || strings.TrimSpace(kind) == "" {
		return nil, errors.New("every durable execution must concern exactly one repository and have a kind")
	}
	result := map[string]any{RepositoryAttribute: repository, KindAttribute: kind}
	if findingID != "" {
		result[FindingAttribute] = findingID
	}
	return result, nil
}
