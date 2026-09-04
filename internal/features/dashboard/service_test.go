package dashboard

import (
	"context"
	"errors"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

func TestCurrentIncludesDurableAuditAndConfiguration(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	observation := snapshot.Observation{SchemaVersion: 3, CollectedAt: "2026-09-03T00:00:00Z", RepositorySource: snapshot.RepositorySource}
	observationReference, err := store.SaveDocument(t.Context(), "observation", "test", observation)
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}
	if err := store.SaveConfiguration(t.Context(), map[string]any{"agent": "codex", "model": "gpt-test", "write-actions": false}); err != nil {
		t.Fatalf("SaveConfiguration() failed: %v", err)
	}
	cycleID, err := store.BeginCycle(t.Context(), "2026-09-03T00:00:00Z")
	if err != nil {
		t.Fatalf("BeginCycle() failed: %v", err)
	}
	if _, err := store.AppendAudit(t.Context(), map[string]any{"cycle_id": cycleID, "repo": "snapcrafters/example", "action": "rerun", "mode": "dry-run", "status": "planned"}); err != nil {
		t.Fatalf("AppendAudit() failed: %v", err)
	}
	if _, err := store.CompleteCycle(t.Context(), state.CycleCompletion{CycleID: cycleID, CollectedAt: observation.CollectedAt, ObservationReference: observationReference}); err != nil {
		t.Fatalf("CompleteCycle() failed: %v", err)
	}
	view, err := New(store).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}
	if len(view.AuditLog) != 1 || view.AuditLog[0].Action != "rerun" || string(view.Configuration["model"]) != `"gpt-test"` {
		t.Fatalf("view audit=%#v configuration=%v", view.AuditLog, view.Configuration)
	}
}

func (r repository) LatestCycleSnapshot(context.Context) (snapshot.Snapshot, error) {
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
			view, err := New(repository{snapshot: test.snapshot}).Current(t.Context())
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
	_, err := New(repository{err: ErrNoSnapshot}).Current(t.Context())
	if !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
