// Package execution adapts DBOS durable workflows to the maintenance harness.
package execution

import (
	"bytes"
	"context"
	"encoding/json"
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

var (
	errMissingDatabasePath         = errors.New("DBOS database path is required")
	errMissingExecutionID          = errors.New("execution ID is required")
	errMissingExecutionCoordinates = errors.New("database path and execution ID are required")
	errExecutionNotFailed          = errors.New("execution is not in ERROR status")
	errExecutionNotFound           = errors.New("execution was not found")
	errEmptyWorkflowOutput         = errors.New("workflow output is empty")
	errInvalidWorkflowAttributes   = errors.New("every durable execution must concern exactly one repository and have a kind")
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
	// RetryOfAttribute links a new remediation run to its terminal predecessor.
	RetryOfAttribute = "retry_of"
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
		return nil, errMissingDatabasePath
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
	launchErr := dbos.Launch(e.context)
	if launchErr != nil {
		return fmt.Errorf("launch DBOS: %w", launchErr)
	}

	e.running.Store(true)

	return nil
}

// Shutdown stops workers after allowing the supplied grace period.
func (e *Engine) Shutdown(timeout time.Duration) error {
	e.running.Store(false)

	shutdownErr := dbos.Shutdown(e.context, timeout)
	if shutdownErr != nil {
		return fmt.Errorf("shut down DBOS: %w", shutdownErr)
	}

	return nil
}

// Running reports whether this process has launched the DBOS executor.
func (e *Engine) Running() bool { return e.running.Load() }

// Cancel requests durable cancellation of an execution and its children.
func (e *Engine) Cancel(id string) error {
	if strings.TrimSpace(id) == "" {
		return errMissingExecutionID
	}

	cancelWorkflowErr := dbos.CancelWorkflow(e.context, id, dbos.WithCancelChildren())
	if cancelWorkflowErr != nil {
		return fmt.Errorf("cancel execution %s: %w", id, cancelWorkflowErr)
	}

	return nil
}

// RetryFailed forks a failed execution from its first operation, preserving its
// immutable input, application version, queue, partition, and attributes.
func RetryFailed(ctx context.Context, databasePath, id string) (string, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(id) == "" {
		return "", errMissingExecutionCoordinates
	}

	databasePath, err := filepath.Abs(databasePath)
	if err != nil {
		return "", fmt.Errorf("resolve DBOS database path: %w", err)
	}

	client, err := dbos.NewClient(ctx, dbos.ClientConfig{
		DatabaseURL: "sqlite:" + databasePath,
		AppName:     ApplicationName,
	})
	if err != nil {
		return "", fmt.Errorf("connect DBOS client: %w", err)
	}

	defer func() { _ = dbos.Shutdown(client, 5*time.Second) }() // Client shutdown does not own workflow execution.

	handle, err := dbos.RetrieveWorkflow[any](client, id)
	if err != nil {
		return "", fmt.Errorf("retrieve execution %s: %w", id, err)
	}

	status, err := handle.GetStatus()
	if err != nil {
		return "", fmt.Errorf("read execution %s status: %w", id, err)
	}

	if status.Status != dbos.WorkflowStatusError {
		return "", fmt.Errorf("%w: %s (status %s)", errExecutionNotFailed, id, status.Status)
	}

	retry, err := dbos.ForkWorkflow[any](client, dbos.ForkWorkflowInput{
		OriginalWorkflowID: id,
		QueueName:          status.QueueName,
		QueuePartitionKey:  status.QueuePartitionKey,
	})
	if err != nil {
		return "", fmt.Errorf("fork failed execution %s: %w", id, err)
	}

	return retry.GetWorkflowID(), nil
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

// Detail returns one harness-owned workflow and its durable step history.
// Step inputs remain private. Structured step outputs are projected for the
// operator UI; large execution artifacts remain in the artifact store.
func (e *Engine) Detail(id string) (Detail, error) {
	if strings.TrimSpace(id) == "" {
		return Detail{}, errMissingExecutionID
	}

	workflows, err := dbos.ListWorkflows(e.context,
		dbos.WithFilterApplicationName(ApplicationName),
		dbos.WithFilterWorkflowIDs(id),
		dbos.WithFilterLimit(1),
	)
	if err != nil {
		return Detail{}, fmt.Errorf("load DBOS workflow %s: %w", id, err)
	}

	if len(workflows) != 1 || workflows[0].ID != id {
		return Detail{}, fmt.Errorf("%w: %s", errExecutionNotFound, id)
	}

	steps, err := dbos.GetWorkflowSteps(e.context, id, dbos.WithStepsLoadOutput(true), dbos.WithStepsLimit(500))
	if err != nil {
		return Detail{}, fmt.Errorf("load DBOS workflow steps %s: %w", id, err)
	}

	result := Detail{
		Projection:         project(workflows[0]),
		WorkflowName:       workflows[0].Name,
		ExecutorID:         workflows[0].ExecutorID,
		ApplicationVersion: workflows[0].ApplicationVersion,
		Steps:              make([]StepProjection, 0, len(steps)),
	}
	for _, step := range steps {
		if !operatorVisibleStep(step.StepName) {
			continue
		}

		projected := StepProjection{
			ID: step.StepID, Name: step.StepName, ChildExecutionID: step.ChildWorkflowID,
			StartedAt: step.StartedAt, CompletedAt: step.CompletedAt, Output: structuredOutput(step.Output),
		}
		if step.Error != nil {
			projected.Error = step.Error.Error()
		}

		result.Steps = append(result.Steps, projected)
	}

	return result, nil
}

// operatorVisibleStep excludes DBOS coordination operations from the stable
// execution projection. Application steps already describe the durable work;
// SDK calls such as recv, sleep, and getResult are journal implementation
// details and can otherwise duplicate the outcome of their associated child
// workflow.
func operatorVisibleStep(name string) bool {
	return !strings.HasPrefix(name, "DBOS.")
}

// Projection is the stable execution shape exposed to the dashboard.
type Projection struct {
	ID           string    `json:"id"`
	ParentID     string    `json:"parent_id,omitempty"`
	Kind         string    `json:"kind"`
	Repository   string    `json:"repository"`
	FindingID    string    `json:"finding_id,omitempty"`
	RetryOf      string    `json:"retry_of,omitempty"`
	Status       string    `json:"status"`
	Attempts     int       `json:"attempts"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	CompletedAt  time.Time `json:"completed_at,omitzero"`
	Error        string    `json:"error,omitempty"`
	Queue        string    `json:"queue,omitempty"`
	ScheduleName string    `json:"schedule_name,omitempty"`
	Outcome      string    `json:"outcome,omitempty"`
	Disposition  string    `json:"disposition,omitempty"`
}

// Detail is the safe, stable execution detail exposed to the dashboard.
type Detail struct {
	Projection
	WorkflowName       string           `json:"workflow_name"`
	ExecutorID         string           `json:"executor_id,omitempty"`
	ApplicationVersion string           `json:"application_version,omitempty"`
	GitHubRun          *GitHubRun       `json:"github_run,omitempty"`
	Steps              []StepProjection `json:"steps"`
}

// GitHubRun describes the GitHub Actions run targeted by a recovery execution.
type GitHubRun struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name,omitempty"`
	URL               string    `json:"url,omitempty"`
	TriggeringAttempt int       `json:"triggering_attempt"`
	CurrentAttempt    int       `json:"current_attempt"`
	RerunCount        int       `json:"rerun_count"`
	Requested         *bool     `json:"requested,omitempty"`
	RequestedAttempt  int       `json:"requested_attempt,omitempty"`
	Status            string    `json:"status,omitempty"`
	Conclusion        string    `json:"conclusion,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitzero"`
	RefreshedAt       time.Time `json:"refreshed_at,omitzero"`
}

// StepProjection describes one durable workflow step and any structured output.
type StepProjection struct {
	ID               int             `json:"id"`
	Name             string          `json:"name"`
	ChildExecutionID string          `json:"child_execution_id,omitempty"`
	StartedAt        time.Time       `json:"started_at,omitzero"`
	CompletedAt      time.Time       `json:"completed_at,omitzero"`
	Error            string          `json:"error,omitempty"`
	Output           json.RawMessage `json:"output,omitempty"`
}

func structuredOutput(value any) json.RawMessage {
	if value == nil {
		return nil
	}

	var data []byte

	switch output := value.(type) {
	case string:
		data = []byte(output)
	case []byte:
		data = output
	case json.RawMessage:
		data = output
	default:
		var err error

		data, err = json.Marshal(output)
		if err != nil {
			return nil
		}
	}

	data = bytes.TrimSpace(data)
	if len(data) == 0 || (data[0] != '{' && data[0] != '[') || !json.Valid(data) {
		return nil
	}

	return append(json.RawMessage(nil), data...)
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

	queue := workflow.QueueName
	if strings.HasPrefix(queue, "_dbos_") {
		queue = ""
	}

	result := Projection{
		ID: workflow.ID, ParentID: workflow.ParentWorkflowID, Kind: attribute(workflow, KindAttribute),
		Repository: attribute(workflow, RepositoryAttribute), FindingID: attribute(workflow, FindingAttribute),
		RetryOf: attribute(workflow, RetryOfAttribute),
		Status:  status, Attempts: workflow.Attempts, CreatedAt: workflow.CreatedAt, UpdatedAt: workflow.UpdatedAt,
		StartedAt: workflow.StartedAt, CompletedAt: workflow.CompletedAt, Queue: queue, ScheduleName: workflow.ScheduleName,
	}
	if result.Kind == "" {
		result.Kind = workflow.Name
	}

	result.Outcome, result.Disposition = workflowOutcome(workflow, result.Kind)
	if workflow.Error != nil {
		result.Error = workflow.Error.Error()
	}

	return result
}

func workflowOutcome(workflow dbos.WorkflowStatus, kind string) (string, string) {
	if workflow.Status != dbos.WorkflowStatusSuccess {
		return "", ""
	}

	if kind == "github-fyi" {
		if strings.HasSuffix(workflow.ID, ":observe") || strings.Contains(workflow.ID, ":observe:") {
			return "disabled", ""
		}

		var written bool
		if decodeWorkflowOutput(workflow.Output, &written) != nil {
			return "", ""
		}

		if written {
			return "comment-sent", ""
		}

		return "not-needed", ""
	}

	var result struct {
		Outcome     string `json:"outcome"`
		Disposition string `json:"disposition"`
	}
	if decodeWorkflowOutput(workflow.Output, &result) != nil {
		return "", ""
	}

	return result.Outcome, result.Disposition
}

func decodeWorkflowOutput(output, target any) error {
	if output == nil {
		return errEmptyWorkflowOutput
	}

	var data []byte

	switch value := output.(type) {
	case string:
		data = []byte(value)
	case []byte:
		data = value
	case json.RawMessage:
		data = value
	default:
		var err error

		data, err = json.Marshal(value)
		if err != nil {
			return err
		}
	}

	return json.Unmarshal(data, target)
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
		return nil, errInvalidWorkflowAttributes
	}

	result := map[string]any{RepositoryAttribute: repository, KindAttribute: kind}
	if findingID != "" {
		result[FindingAttribute] = findingID
	}

	return result, nil
}
