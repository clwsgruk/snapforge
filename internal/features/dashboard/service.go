package dashboard

import (
	"context"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

var ErrNoSnapshot = snapshot.ErrNoSnapshot

type SnapshotRepository interface {
	LatestSnapshot(context.Context) (snapshot.Snapshot, error)
}

type Service struct {
	repository SnapshotRepository
}

type View struct {
	snapshot.Snapshot
	Summary Summary `json:"summary"`
}

type Summary struct {
	RepositoryCount  int    `json:"repository_count"`
	FailedCount      int    `json:"failed_count"`
	InProgressCount  int    `json:"in_progress_count"`
	NeedsReviewCount int    `json:"needs_review_count"`
	Health           string `json:"health"`
}

func NewService(repository SnapshotRepository) *Service {
	return &Service{repository: repository}
}

func (service *Service) Current(ctx context.Context) (View, error) {
	snapshot, err := service.repository.LatestSnapshot(ctx)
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
	return View{
		Snapshot: snapshot,
		Summary: Summary{
			RepositoryCount:  len(snapshot.Repositories),
			FailedCount:      len(snapshot.FailedRuns),
			InProgressCount:  len(snapshot.InProgressRuns),
			NeedsReviewCount: needsReview,
			Health:           health,
		},
	}, nil
}
