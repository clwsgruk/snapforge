package dashboard

import (
	"context"
	"testing"

	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/state"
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

	_, err = store.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{"repositories": []string{"snapcrafters/example"}})
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"write-actions": false})
	if saveConfigurationErr != nil {
		t.Fatalf("SaveConfiguration() failed: %v", saveConfigurationErr)
	}

	_, appendAuditErr := store.AppendAudit(t.Context(), map[string]any{"repo": "snapcrafters/example", "action": "rerun", "mode": "dry-run", "status": "planned"})
	if appendAuditErr != nil {
		t.Fatalf("AppendAudit() failed: %v", appendAuditErr)
	}

	view, err := New(store).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if len(view.AuditLog) != 1 || view.AuditLog[0].Action != "rerun" || string(view.Configuration["write-actions"]) != "false" {
		t.Fatalf("view audit=%#v configuration=%v", view.AuditLog, view.Configuration)
	}
}

func TestCurrentIncludesConfigurationBeforeFirstSnapshot(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"runner-root": "/var/lib/runner"})
	if saveConfigurationErr != nil {
		t.Fatalf("SaveConfiguration() failed: %v", saveConfigurationErr)
	}

	view, err := New(store).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if view.Summary.Health != "starting" || string(view.Configuration["runner-root"]) != `"/var/lib/runner"` {
		t.Fatalf("health=%q configuration=%v", view.Summary.Health, view.Configuration)
	}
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

func TestNoSnapshotReturnsStartingView(t *testing.T) {
	view, err := New(repository{err: ErrNoSnapshot}).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if view.Summary.Health != "starting" {
		t.Fatalf("health=%q, want starting", view.Summary.Health)
	}
}
