// Package maintenance orchestrates repository-scoped durable maintenance workflows.
package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/features/notification"
	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errMissingMaintenanceDependencies = errors.New("maintenance engine, store, and GitHub gateway are required")
	errMissingDiscoveryRequestID      = errors.New("discovery request ID is required")
	errMissingDiscoveryCoordinates    = errors.New("database path and discovery request ID are required")
	errMissingRepositoryRequest       = errors.New("repository and request ID are required")
	errMissingCancellationActor       = errors.New("cancellation actor is required")
	errMissingRerunRequestID          = errors.New("rerun request ID is required")
	errMissingRerunActor              = errors.New("rerun actor is required")
	errInvalidRerunOverride           = errors.New("only failed GitHub rerun executions can be overridden")
)

const (
	// RuntimeVersion isolates incompatible durable step results and workflow layouts.
	// Bump it when an existing DBOS journal cannot safely replay the new code.
	RuntimeVersion = "maintenance-v3"

	discoveryQueueName       = "repository-discovery"
	discoveryWorkflow        = "maintenance.discovery"
	repositoryQueueName      = "repository-maintenance"
	mutationQueueName        = "github-mutations"
	discoverySchedule        = "hourly-repository-discovery"
	snapcraftCleanupSchedule = "stale-snapcraft-container-cleanup"
)

// Config configures durable maintenance policy.
type Config struct {
	// AnalyticsHistoryDays bounds read-only history collection; zero disables it.
	AnalyticsHistoryDays int
	// AnalyticsRetentionDays limits expanded analytics inputs; zero uses 180 days.
	AnalyticsRetentionDays int
	Collection             collection.Options
	Schedule               string
	WritesEnabled          bool
	NotificationUser       string
	Remediators            []remediation.Remediator
	Validators             *validation.Registry
	Artifacts              *artifact.Store
	Stager                 remediation.Stager
	ValidationArch         string
	ValidationTimeout      time.Duration
	AgentClassifier        triage.Classifier
	// PagesPollInterval defaults to one minute between at most five durable checks.
	PagesPollInterval time.Duration
}

// Gateway provides the GitHub operations needed by maintenance workflows.
type Gateway interface {
	collection.Gateway
	recovery.GitHub
	notification.GitHub
}

// ActivityRecorder observes actual local attempts inside durable step closures.
// Calls may overlap and repeat on retries. Journal replay makes no calls.
// Implementations must be safe for concurrent use and return promptly.
type ActivityRecorder interface {
	MaintenanceStarted(phase string)
	MaintenanceFinished(phase string, started time.Time, err error)
}

// ContainerCleaner removes only stopped Snapcraft build instances older than cutoff.
// Calls must be safe to repeat when a DBOS step is retried after interruption.
type ContainerCleaner interface {
	CleanupSnapcraftContainers(context.Context, time.Time) (CleanupResult, error)
}

// CleanupResult summarizes a scheduled host cleanup for the Runs page.
type CleanupResult struct {
	Removed []string `json:"removed"`
	Skipped int      `json:"skipped"`
}

// Dependencies supplies process-owned services to the maintenance feature.
type Dependencies struct {
	// Activity is optional process-local instrumentation, independent of workflow state.
	Activity ActivityRecorder
	Cleaner  ContainerCleaner
	Engine   *execution.Engine
	Store    *state.Store
	Gateway  Gateway
	Logger   *slog.Logger
}

// Service registers and starts the maintenance workflow harness.
type Service struct {
	activity    ActivityRecorder
	cleaner     ContainerCleaner
	config      atomic.Pointer[Config]
	engine      *execution.Engine
	store       *state.Store
	gateway     Gateway
	collector   *collection.Service
	triage      *triage.Service
	rerunner    *recovery.Rerunner
	historyQ    dbos.Queue
	discoveryQ  dbos.Queue
	repositoryQ dbos.Queue
	mutationQ   dbos.Queue
	agentQ      dbos.Queue
	validationQ dbos.Queue
	remediators []remediation.Remediator
	validators  *validation.Registry
	artifacts   *artifact.Store
	stager      remediation.Stager
	logger      *slog.Logger
}

// New assembles maintenance workflows without launching DBOS.
func New(config Config, dependencies Dependencies) (*Service, error) {
	if dependencies.Engine == nil || dependencies.Store == nil || dependencies.Gateway == nil {
		return nil, errMissingMaintenanceDependencies
	}

	if config.Schedule == "" {
		config.Schedule = "0 0 * * * *"
	}

	if config.ValidationArch == "" {
		config.ValidationArch = "amd64"
	}

	if config.ValidationTimeout <= 0 {
		config.ValidationTimeout = 2 * time.Hour
	}

	if dependencies.Logger == nil {
		dependencies.Logger = slog.Default()
	}

	_, newErr := notification.New(dependencies.Gateway, config.NotificationUser)
	if newErr != nil {
		return nil, newErr
	}

	s := &Service{
		activity: dependencies.Activity,
		cleaner:  dependencies.Cleaner,
		engine:   dependencies.Engine, store: dependencies.Store, gateway: dependencies.Gateway, collector: collection.New(dependencies.Gateway, dependencies.Store),
		triage: triage.New(triage.Registry(), config.AgentClassifier), rerunner: recovery.New(dependencies.Gateway), logger: dependencies.Logger,
		remediators: config.Remediators, validators: config.Validators, artifacts: config.Artifacts, stager: config.Stager,
	}
	s.config.Store(&config)

	ctx := dependencies.Engine.Context()

	var err error

	s.discoveryQ, err = dbos.RegisterQueue(ctx, discoveryQueueName,
		dbos.WithGlobalConcurrency(1), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register discovery queue: %w", err)
	}

	s.repositoryQ, err = dbos.RegisterQueue(ctx, repositoryQueueName,
		dbos.WithPartitionQueue(), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register repository queue: %w", err)
	}

	s.agentQ, err = dbos.RegisterQueue(ctx, "agent-remediation", dbos.WithGlobalConcurrency(1), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register agent queue: %w", err)
	}

	s.validationQ, err = dbos.RegisterQueue(ctx, "snap-validation", dbos.WithGlobalConcurrency(1), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register validation queue: %w", err)
	}

	s.mutationQ, err = dbos.RegisterQueue(ctx, mutationQueueName,
		dbos.WithPartitionQueue(), dbos.WithGlobalConcurrency(1), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register mutation queue: %w", err)
	}

	s.historyQ, err = dbos.RegisterQueue(ctx, "classifier-history", dbos.WithPartitionQueue(), dbos.WithGlobalConcurrency(1), dbos.WithQueueOnConflict(dbos.QueueConflictUpdateIfLatestVersion))
	if err != nil {
		return nil, fmt.Errorf("register classifier history queue: %w", err)
	}

	dbos.RegisterWorkflow(ctx, s.classifierHistoryWorkflow, dbos.WithWorkflowName("maintenance.classifier-history"))
	dbos.RegisterWorkflow(ctx, s.scheduledDiscovery, dbos.WithWorkflowName("maintenance.scheduled-discovery"))
	dbos.RegisterWorkflow(ctx, s.scheduledSnapcraftCleanup, dbos.WithWorkflowName("maintenance.snapcraft-cleanup"))
	dbos.RegisterWorkflow(ctx, s.discoveryWorkflow, dbos.WithWorkflowName(discoveryWorkflow))
	dbos.RegisterWorkflow(ctx, s.repositoryWorkflow, dbos.WithWorkflowName("maintenance.repository-scan"))
	dbos.RegisterWorkflow(ctx, s.findingWorkflow, dbos.WithWorkflowName("maintenance.finding"))
	dbos.RegisterWorkflow(ctx, s.rerunWorkflow, dbos.WithWorkflowName("maintenance.rerun"))
	dbos.RegisterWorkflow(ctx, s.notifyWorkflow, dbos.WithWorkflowName("maintenance.notify"))
	dbos.RegisterWorkflow(ctx, s.remediationWorkflow, dbos.WithWorkflowName("maintenance.remediate"))
	dbos.RegisterWorkflow(ctx, s.agentWorkflow, dbos.WithWorkflowName("maintenance.agent-remediation"))
	dbos.RegisterWorkflow(ctx, s.validationWorkflow, dbos.WithWorkflowName("maintenance.snap-validation"))

	return s, nil
}

// ApplySchedule creates or updates the durable discovery and cleanup schedules after launch.
func (s *Service) ApplySchedule() error {
	config := s.currentConfig()

	applySchedulesErr := dbos.ApplySchedules(s.engine.Context(), []dbos.ScheduleSpec{{
		ScheduleName: discoverySchedule, Schedule: config.Schedule, Workflow: s.scheduledDiscovery,
	}, {
		ScheduleName: snapcraftCleanupSchedule, Schedule: "0 0 */3 * * *", Workflow: s.scheduledSnapcraftCleanup,
	}})
	if applySchedulesErr != nil {
		return applySchedulesErr
	}

	return errors.Join(dbos.ResumeSchedule(s.engine.Context(), discoverySchedule), dbos.ResumeSchedule(s.engine.Context(), snapcraftCleanupSchedule))
}

// UpdatePolicy atomically changes settings read by future workflow decisions.
func (s *Service) UpdatePolicy(config Config) error {
	current := s.currentConfig()
	config.Remediators = current.Remediators
	config.Validators = current.Validators
	config.Artifacts = current.Artifacts
	config.Stager = current.Stager
	config.ValidationArch = current.ValidationArch
	config.AgentClassifier = current.AgentClassifier
	config.AnalyticsHistoryDays = current.AnalyticsHistoryDays
	config.AnalyticsRetentionDays = current.AnalyticsRetentionDays

	_, newErr := notification.New(s.gateway, config.NotificationUser)
	if newErr != nil {
		return newErr
	}

	s.config.Store(&config)

	return nil
}

func (s *Service) currentConfig() Config { return *s.config.Load() }

// DisableWrites immediately closes the mutation gate after a policy recovery failure.
func (s *Service) DisableWrites() {
	for {
		current := s.config.Load()
		next := *current
		next.WritesEnabled = false

		next.Collection.DryRun = true
		if s.config.CompareAndSwap(current, &next) {
			return
		}
	}
}

// PauseSchedule disables durable maintenance crons registered previously.
func (s *Service) PauseSchedule() error {
	schedules, err := dbos.ListSchedules(s.engine.Context())
	if err != nil {
		return err
	}

	var pauseErrors []error

	for _, schedule := range schedules {
		if schedule.ScheduleName == discoverySchedule || schedule.ScheduleName == snapcraftCleanupSchedule {
			pauseErrors = append(pauseErrors, dbos.PauseSchedule(s.engine.Context(), schedule.ScheduleName))
		}
	}

	return errors.Join(pauseErrors...)
}

// Discover enqueues an immediate inventory discovery and returns its durable ID.
func (s *Service) Discover(requestID string) (string, error) {
	if strings.TrimSpace(requestID) == "" {
		return "", errMissingDiscoveryRequestID
	}

	handle, err := dbos.Enqueue[discoveryResult](s.engine.Context(), discoveryQueueName, discoveryWorkflow, time.Now().UTC(),
		dbos.WithEnqueueWorkflowID("discovery:"+safe(requestID)))
	if err != nil {
		return "", fmt.Errorf("enqueue repository discovery: %w", err)
	}

	return handle.GetWorkflowID(), nil
}

// EnqueueDiscovery uses a client-only DBOS connection so an operational
// command cannot compete with or cancel work owned by the service executor.
func EnqueueDiscovery(ctx context.Context, databasePath, requestID string) (string, error) {
	if strings.TrimSpace(databasePath) == "" || strings.TrimSpace(requestID) == "" {
		return "", errMissingDiscoveryCoordinates
	}

	client, err := dbos.NewClient(ctx, dbos.ClientConfig{
		DatabaseURL: "sqlite:" + databasePath,
		AppName:     execution.ApplicationName,
	})
	if err != nil {
		return "", fmt.Errorf("connect DBOS client: %w", err)
	}

	defer func() { _ = dbos.Shutdown(client, 5*time.Second) }() // Client shutdown does not own workflow execution.

	handle, err := dbos.Enqueue[discoveryResult](client, discoveryQueueName, discoveryWorkflow, time.Now().UTC(),
		dbos.WithEnqueueWorkflowID("discovery:"+safe(requestID)))
	if err != nil {
		return "", fmt.Errorf("enqueue repository discovery: %w", err)
	}

	return handle.GetWorkflowID(), nil
}

// Scan enqueues an immediate repository scan, coalesced by caller-supplied request ID.
func (s *Service) Scan(repository, requestID string) (string, error) {
	repository = normalizeRepository(repository)
	if repository == "" || strings.TrimSpace(requestID) == "" {
		return "", errMissingRepositoryRequest
	}

	attributes, err := execution.Attributes(repository, "repository-scan", "")
	if err != nil {
		return "", err
	}

	workflowID := "repository-scan:" + safe(repository) + ":" + safe(requestID)

	handle, err := dbos.RunWorkflow(s.engine.Context(), s.repositoryWorkflow, RepositoryInput{Repository: repository},
		dbos.WithWorkflowID(workflowID), dbos.WithWorkflowAttributes(attributes), dbos.WithQueue(s.repositoryQ),
		dbos.WithQueuePartitionKey(repository))
	if err != nil {
		return "", fmt.Errorf("enqueue repository scan: %w", err)
	}

	return handle.GetWorkflowID(), nil
}

// Executions returns the dashboard execution projection.
func (s *Service) Executions(limit int) ([]execution.Projection, error) { return s.engine.List(limit) }

// ExecutionPage returns a repository-backed page of aggregate parent runs.
func (s *Service) ExecutionPage(query execution.PageQuery) (execution.Page, error) {
	return s.engine.ListPage(query)
}

// Cancel requests cancellation of a durable workflow and its children and records the authenticated operator.
func (s *Service) Cancel(id, actor string) error {
	if strings.TrimSpace(actor) == "" {
		return errMissingCancellationActor
	}

	detail, err := s.engine.Detail(id)
	if err != nil {
		return err
	}

	cancelErr := s.engine.Cancel(id)
	if cancelErr != nil {
		return cancelErr
	}

	_, err = s.store.AppendActionEvent(s.engine.Context(), state.ActionEvent{
		EventKey: "cancelled-run:" + id, Action: "cancelled-run", ActorType: state.ActionActorOperator,
		ActorIdentity: actor, ExecutionID: id, Repository: detail.Repository,
	})

	return err
}

// ManualRerun enqueues an operator-approved full GitHub workflow rerun for a
// failed automatic-rerun execution. The original execution remains immutable.
func (s *Service) ManualRerun(executionID, requestID, actor string) (string, error) {
	if !s.currentConfig().WritesEnabled {
		return "", errWritesDisabled
	}

	if strings.TrimSpace(requestID) == "" {
		return "", errMissingRerunRequestID
	}

	if strings.TrimSpace(actor) == "" {
		return "", errMissingRerunActor
	}

	detail, err := s.engine.Detail(executionID)
	if err != nil {
		return "", err
	}

	if detail.Kind != "automatic-rerun" || detail.Status != "failed" || detail.FindingID == "" {
		return "", errInvalidRerunOverride
	}

	finding, err := s.store.Finding(s.engine.Context(), detail.FindingID)
	if err != nil {
		return "", fmt.Errorf("load rerun finding: %w", err)
	}

	input := findingInput{Finding: finding, ObservationRef: finding.ObservationRef, RerunOverride: true, Operator: actor}

	attributes, err := execution.Attributes(finding.Repository, "automatic-rerun", finding.ID)
	if err != nil {
		return "", err
	}

	handle, err := dbos.RunWorkflow(s.engine.Context(), s.rerunWorkflow, input,
		dbos.WithWorkflowID("rerun-override:"+safe(finding.ID)+":"+safe(requestID)), dbos.WithWorkflowAttributes(attributes),
		dbos.WithQueue(s.mutationQ), dbos.WithQueuePartitionKey(finding.Repository))
	if err != nil {
		return "", fmt.Errorf("enqueue GitHub workflow rerun override: %w", err)
	}

	return handle.GetWorkflowID(), nil
}

// SendDecision wakes a workflow waiting on a dashboard decision.
func (s *Service) SendDecision(executionID string, decision harness.Decision) error {
	return dbos.Send(s.engine.Context(), executionID, decision, "decision")
}

// DeliverDecisions drains the transactional dashboard-decision outbox into DBOS.
func (s *Service) DeliverDecisions(ctx context.Context) error {
	_, queueInvalidatedDecisionsErr := s.store.QueueInvalidatedDecisions(ctx)
	if queueInvalidatedDecisionsErr != nil {
		return queueInvalidatedDecisionsErr
	}

	items, err := s.store.PendingDecisions(ctx, 100)
	if err != nil {
		return err
	}

	for _, item := range items {
		var decision harness.Decision

		unmarshalErr := json.Unmarshal(item.Payload, &decision)
		if unmarshalErr != nil {
			return fmt.Errorf("decode decision %s: %w", item.ActionID, unmarshalErr)
		}

		sendDecisionErr := s.SendDecision(item.ExecutionID, decision)
		if sendDecisionErr != nil {
			return fmt.Errorf("deliver decision %s: %w", item.ActionID, sendDecisionErr)
		}

		markDecisionDeliveredErr := s.store.MarkDecisionDelivered(ctx, item.ActionID)
		if markDecisionDeliveredErr != nil {
			return fmt.Errorf("mark decision %s delivered: %w", item.ActionID, markDecisionDeliveredErr)
		}
	}

	return nil
}

func normalizeRepository(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	if !strings.Contains(value, "/") {
		value = "snapcrafters/" + value
	}

	if !strings.HasPrefix(value, "snapcrafters/") || strings.Count(value, "/") != 1 {
		return ""
	}

	return value
}

func safe(value string) string {
	value = strings.NewReplacer("/", "-", ":", "-", " ", "-").Replace(strings.ToLower(value))

	return strings.Trim(value, "-")
}
