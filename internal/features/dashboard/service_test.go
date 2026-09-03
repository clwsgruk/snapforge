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

func (r repository) LatestSnapshot(context.Context) (snapshot.Snapshot, error) {
	return r.snapshot, r.err
}
func TestSummaryHealth(t *testing.T) {
	cases := []struct {
		name, want string
		snapshot   snapshot.Snapshot
	}{
		{name: "healthy", want: "healthy", snapshot: snapshot.EmptySnapshot()},
		{name: "failures", want: "attention", snapshot: func() snapshot.Snapshot {
			s := snapshot.EmptySnapshot()
			s.FailedRuns = []snapshot.WorkflowRun{{Repository: "snapcrafters/example"}}
			return s
		}()},
		{name: "config", want: "degraded", snapshot: func() snapshot.Snapshot {
			s := snapshot.EmptySnapshot()
			s.ConfigErrors = []snapshot.ConfigError{{Message: "broken"}}
			return s
		}()},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			view, err := NewService(repository{snapshot: test.snapshot}).Current(t.Context())
			if err != nil {
				t.Fatalf("Current() failed: %v", err)
			}
			if view.Summary.Health != test.want {
				t.Fatalf("health=%s", view.Summary.Health)
			}
		})
	}
}
func TestNoSnapshotErrorPropagates(t *testing.T) {
	_, err := NewService(repository{err: ErrNoSnapshot}).Current(t.Context())
	if !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
