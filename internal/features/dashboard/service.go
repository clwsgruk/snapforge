// Package dashboard builds the dashboard read model from completed monitor cycles.
package dashboard

import (
	"context"
	"encoding/json"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

// ErrNoSnapshot reports that no monitor snapshot is available yet.
var ErrNoSnapshot = snapshot.ErrNoSnapshot

// CycleRepository loads the dashboard state for the latest successful monitor cycle.
type CycleRepository interface {
	LatestCycleSnapshot(context.Context) (snapshot.Snapshot, error)
}

// Service builds dashboard views from successful monitor cycles.
type Service struct {
	repository CycleRepository
}

// View is the dashboard API read model.
type View struct {
	snapshot.Snapshot
	Summary       Summary                    `json:"summary"`
	AuditLog      []state.AuditEntry         `json:"audit_log"`
	Configuration map[string]json.RawMessage `json:"configuration"`
}

// Summary contains dashboard status counts and overall health.
type Summary struct {
	RepositoryCount  int    `json:"repository_count"`
	FailedCount      int    `json:"failed_count"`
	InProgressCount  int    `json:"in_progress_count"`
	NeedsReviewCount int    `json:"needs_review_count"`
	Health           string `json:"health"`
}

// NewService returns a dashboard service backed by repository.
func NewService(repository CycleRepository) *Service {
	return &Service{repository: repository}
}

// Current returns the dashboard view for the latest successful monitor cycle.
func (s *Service) Current(ctx context.Context) (View, error) {
	snapshot, err := s.repository.LatestCycleSnapshot(ctx)
	if err != nil {
		return View{}, err
	}
	health := "healthy"
	if len(snapshot.ConfigErrors) > 0 {
		health = "degraded"
	} else if len(snapshot.FailedRuns) > 0 {
		health = "attention"
	}
	needsReview := len(snapshot.ConfigErrors)
	for _, classification := range snapshot.Classifications {
		if classification.NeedsHuman {
			needsReview++
		}
	}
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
		Snapshot:      snapshot,
		AuditLog:      auditLog,
		Configuration: configuration,
		Summary: Summary{
			RepositoryCount:  len(snapshot.Repositories),
			FailedCount:      len(snapshot.FailedRuns),
			InProgressCount:  len(snapshot.InProgressRuns),
			NeedsReviewCount: needsReview,
			Health:           health,
		},
	}, nil
}
