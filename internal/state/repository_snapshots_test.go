package state

import (
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

func TestLatestCycleSnapshotAggregatesLatestRepositoryObservations(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	if _, err := store.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{
		"repositories": []string{"beta", "alpha"},
	}); err != nil {
		t.Fatalf("SaveDocument(inventory) failed: %v", err)
	}

	observations := []map[string]any{
		{
			"schema_version": 3, "repository": "snapcrafters/alpha", "collected_at": "2026-09-03T00:00:00Z",
			"failed_runs": []map[string]any{{"repo": "snapcrafters/alpha", "id": 1}},
		},
		{
			"schema_version": 3, "repository": "snapcrafters/beta", "collected_at": "2026-09-03T00:01:00Z",
			"workflows":        []map[string]any{{"repo": "snapcrafters/beta", "name": "Release", "path": "release.yaml", "state": "disabled_manually"}},
			"collector_errors": []map[string]any{{"scope": "beta", "message": "GitHub request failed"}},
		},
		{
			"schema_version": 3, "repository": "snapcrafters/alpha", "collected_at": "2026-09-03T00:02:00Z",
			"in_progress_runs": []map[string]any{{"repo": "snapcrafters/alpha", "id": 2}},
		},
	}
	for index, observation := range observations {
		reference, err := store.CreateDocument(t.Context(), "repository_observation", "observation", observation)
		if err != nil {
			t.Fatalf("CreateDocument(%d) failed: %v", index, err)
		}
		repository := []string{"alpha", "beta", "alpha"}[index]
		if err := store.CacheDocument(t.Context(), "repository-observation", repository, reference); err != nil {
			t.Fatalf("CacheDocument(%d) failed: %v", index, err)
		}
	}

	current, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if current.CollectedAt != "2026-09-03T00:02:00Z" {
		t.Errorf("collected_at=%q, want latest repository time", current.CollectedAt)
	}
	if len(current.Repositories) != 2 || current.Repositories[0] != "alpha" || current.Repositories[1] != "beta" {
		t.Errorf("repositories=%v, want [alpha beta]", current.Repositories)
	}
	if len(current.FailedRuns) != 0 || len(current.InProgressRuns) != 1 || current.InProgressRuns[0].ID != 2 {
		t.Errorf("runs failed=%v in_progress=%v, want only latest alpha observation", current.FailedRuns, current.InProgressRuns)
	}
	if len(current.DisabledWorkflows) != 1 || current.DisabledWorkflows[0].Repository != "snapcrafters/beta" {
		t.Errorf("disabled_workflows=%v, want beta workflow", current.DisabledWorkflows)
	}
	if len(current.ConfigErrors) != 1 || current.ConfigErrors[0].Message != "GitHub request failed" {
		t.Errorf("config_errors=%v, want collector error", current.ConfigErrors)
	}
}

func TestLatestCycleSnapshotFallsBackToLegacyCycle(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.

	observation := snapshot.Observation{SchemaVersion: 3, CollectedAt: "2026-09-03T00:00:00Z", Repositories: []string{"legacy"}}
	reference, err := store.SaveDocument(t.Context(), "observation", "legacy", observation)
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}
	cycleID, err := store.BeginCycle(t.Context(), observation.CollectedAt)
	if err != nil {
		t.Fatalf("BeginCycle() failed: %v", err)
	}
	if _, err := store.CompleteCycle(t.Context(), CycleCompletion{CycleID: cycleID, CollectedAt: observation.CollectedAt, ObservationReference: reference}); err != nil {
		t.Fatalf("CompleteCycle() failed: %v", err)
	}

	current, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if len(current.Repositories) != 1 || current.Repositories[0] != "legacy" {
		t.Errorf("repositories=%v, want legacy cycle", current.Repositories)
	}
}
