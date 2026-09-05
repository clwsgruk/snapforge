// Package dashboard builds the dashboard read model from completed monitor cycles.
package dashboard

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

// ErrNoSnapshot reports that no monitor snapshot is available yet.
var ErrNoSnapshot = snapshot.ErrNoSnapshot

// Repository loads dashboard state from the latest durable observations.
type Repository interface {
	LatestSnapshot(context.Context) (snapshot.Snapshot, error)
}

// Service builds dashboard views from durable repository observations.
type Service struct {
	repository Repository
	executions ExecutionProvider
}

// ExecutionProvider returns the maintenance harness execution projection.
type ExecutionProvider interface {
	Executions(int) ([]execution.Projection, error)
}

// View is the dashboard API read model.
type View struct {
	snapshot.Snapshot
	Summary               Summary                    `json:"summary"`
	AuditLog              []state.AuditEntry         `json:"audit_log"`
	Configuration         map[string]json.RawMessage `json:"configuration"`
	Findings              []harness.Finding          `json:"findings"`
	ClassificationHistory []harness.Classification   `json:"classification_history"`
	ActionItems           []harness.ActionItem       `json:"action_items"`
	ActionSourceURLs      map[string]string          `json:"action_source_urls"`
	ApprovalReviews       map[string]ApprovalReview  `json:"approval_reviews"`
	Executions            []execution.Projection     `json:"executions"`
}

// Summary contains dashboard status counts and overall health.
type Summary struct {
	RepositoryCount  int    `json:"repository_count"`
	FailedCount      int    `json:"failed_count"`
	InProgressCount  int    `json:"in_progress_count"`
	NeedsReviewCount int    `json:"needs_review_count"`
	Health           string `json:"health"`
}

// New returns a dashboard service backed by repository.
func New(repository Repository, providers ...ExecutionProvider) *Service {
	s := &Service{repository: repository}
	if len(providers) > 0 {
		s.executions = providers[0]
	}
	return s
}

// Current returns the dashboard view for the latest repository observations.
func (s *Service) Current(ctx context.Context) (View, error) {
	current, err := s.repository.LatestSnapshot(ctx)
	hasSnapshot := err == nil
	if err != nil && !errors.Is(err, ErrNoSnapshot) {
		return View{}, err
	}
	if errors.Is(err, ErrNoSnapshot) {
		current = snapshot.EmptySnapshot()
	}
	findings, classifications, actionItems := []harness.Finding{}, []harness.Classification{}, []harness.ActionItem{}
	if repository, ok := s.repository.(interface {
		Findings(context.Context, harness.FindingStatus, int) ([]harness.Finding, error)
		Classifications(context.Context, string, int) ([]harness.Classification, error)
		ActionItems(context.Context, harness.ActionState, int) ([]harness.ActionItem, error)
	}); ok {
		findings, err = repository.Findings(ctx, "", 200)
		if err != nil {
			return View{}, err
		}
		classifications, err = repository.Classifications(ctx, "", 200)
		if err != nil {
			return View{}, err
		}
		actionItems, err = repository.ActionItems(ctx, "", 200)
		if err != nil {
			return View{}, err
		}
	}
	current.FailedRuns = append([]snapshot.WorkflowRun{}, current.FailedRuns...)
	findings = append([]harness.Finding{}, findings...)
	for index, run := range current.FailedRuns {
		pinned := run.AttemptURL()
		current.FailedRuns[index].URL = pinned
		for index := range findings {
			if findings[index].Kind == "failed-run" && findings[index].Repository == run.Repository && findings[index].SourceURL == run.URL {
				findings[index].SourceURL = pinned
			}
		}
	}
	sources := s.actionSources(actionItems)
	approvalReviews, err := s.approvalReviews(ctx, actionItems, sources)
	if err != nil {
		return View{}, err
	}
	executions := []execution.Projection{}
	if s.executions != nil {
		executions, err = s.executions.Executions(200)
		if err != nil {
			return View{}, err
		}
	}
	health := "healthy"
	if !hasSnapshot {
		health = "starting"
	} else if len(current.ConfigErrors) > 0 {
		health = "degraded"
	} else if len(current.FailedRuns) > 0 || openFailureCount(findings) > 0 {
		health = "attention"
	}
	needsReview := len(current.ConfigErrors) + pendingActionCount(actionItems)
	auditLog := []state.AuditEntry{}
	if repository, ok := s.repository.(interface {
		AuditLog(context.Context, int) ([]state.AuditEntry, error)
	}); ok {
		auditLog, err = repository.AuditLog(ctx, 100)
		if err != nil {
			return View{}, err
		}
	}
	configuration := map[string]json.RawMessage{}
	if repository, ok := s.repository.(interface {
		Configuration(context.Context) (map[string]json.RawMessage, error)
	}); ok {
		configuration, err = repository.Configuration(ctx)
		if err != nil {
			return View{}, err
		}
	}
	return View{
		Snapshot:         current,
		AuditLog:         auditLog,
		Configuration:    configuration,
		ApprovalReviews:  approvalReviews,
		ActionSourceURLs: sources,
		Findings:         findings, ClassificationHistory: classifications, ActionItems: actionItems, Executions: executions,
		Summary: Summary{
			RepositoryCount:  max(len(current.Repositories), findingRepositoryCount(findings)),
			FailedCount:      max(len(current.FailedRuns), openFailureCount(findings)),
			InProgressCount:  len(current.InProgressRuns) + activeExecutionCount(executions),
			NeedsReviewCount: needsReview,
			Health:           health,
		},
	}, nil
}

func openFailureCount(findings []harness.Finding) int {
	result := 0
	for _, finding := range findings {
		if finding.Status == harness.FindingOpen && finding.Kind == "failed-run" {
			result++
		}
	}
	return result
}

func pendingActionCount(items []harness.ActionItem) int {
	result := 0
	for _, item := range items {
		if item.State == harness.ActionPending {
			result++
		}
	}
	return result
}

func activeExecutionCount(items []execution.Projection) int {
	result := 0
	for _, item := range items {
		if item.Status == "running" || item.Status == "queued" || item.Status == "retrying" {
			result++
		}
	}
	return result
}

func findingRepositoryCount(findings []harness.Finding) int {
	repositories := map[string]bool{}
	for _, finding := range findings {
		repositories[finding.Repository] = true
	}
	return len(repositories)
}
