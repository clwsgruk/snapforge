package dashboard

import (
	"context"
	"errors"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

func (repo repository) LatestSnapshot(context.Context) (snapshot.Snapshot, error) {
	return repo.snapshot, repo.err
}
func TestSummaryHealth(t *testing.T) {
	cases := []struct {
		name, want string
		snapshot   snapshot.Snapshot
	}{{"healthy", "healthy", snapshot.EmptySnapshot()}, {"failures", "attention", func() snapshot.Snapshot {
		s := snapshot.EmptySnapshot()
		s.FailedRuns = []snapshot.WorkflowRun{{Repository: "snapcrafters/example"}}
		return s
	}()}, {"config", "degraded", func() snapshot.Snapshot {
		s := snapshot.EmptySnapshot()
		s.ConfigErrors = []snapshot.ConfigError{{Message: "broken"}}
		return s
	}()}}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			view, err := NewService(repository{snapshot: test.snapshot}).Current(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if view.Summary.Health != test.want {
				t.Fatalf("health=%s", view.Summary.Health)
			}
		})
	}
}
func TestNoSnapshotErrorPropagates(t *testing.T) {
	_, err := NewService(repository{err: ErrNoSnapshot}).Current(context.Background())
	if !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
