package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

func TestCompleteAndLoadLatestCycle(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	for index, collectedAt := range []string{"2026-09-01T00:00:00Z", "2026-09-02T00:00:00Z"} {
		observation := snapshot.Observation{SchemaVersion: 3, CollectedAt: collectedAt, RepositorySource: snapshot.RepositorySource, Repositories: []string{collectedAt}}
		reference, err := store.SaveDocument(t.Context(), "observation", collectedAt, observation)
		if err != nil {
			t.Fatalf("SaveDocument(%d) failed: %v", index, err)
		}
		cycleID, err := store.BeginCycle(t.Context(), collectedAt)
		if err != nil {
			t.Fatalf("BeginCycle(%d) failed: %v", index, err)
		}
		if _, err := store.CompleteCycle(t.Context(), CycleCompletion{CycleID: cycleID, CollectedAt: collectedAt, ObservationReference: reference}); err != nil {
			t.Fatalf("CompleteCycle(%d) failed: %v", index, err)
		}
	}
	latest, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if latest.CollectedAt != "2026-09-02T00:00:00Z" {
		t.Fatalf("latest=%s", latest.CollectedAt)
	}
}

func TestConfigurationAndAuditAreStructured(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	if err := store.SaveConfiguration(t.Context(), map[string]any{"agent": "codex", "model": "gpt-test", "write-actions": false}); err != nil {
		t.Fatalf("SaveConfiguration() failed: %v", err)
	}
	configuration, err := store.Configuration(t.Context())
	if err != nil {
		t.Fatalf("Configuration() failed: %v", err)
	}
	if string(configuration["model"]) != `"gpt-test"` || string(configuration["write-actions"]) != "false" {
		t.Fatalf("configuration=%v", configuration)
	}
	record := map[string]any{"recorded_at": "2026-09-03T00:00:00Z", "repo": "snapcrafters/example", "action": "workflow-filename-pr", "mode": "write-prs", "status": "failed", "dedupe_key": "key", "url": "https://github.com/snapcrafters/example/pull/42", "pr_number": 42, "error_code": "push_failed", "reason": "push rejected"}
	if _, err := store.AppendAudit(t.Context(), record); err != nil {
		t.Fatalf("AppendAudit() failed: %v", err)
	}
	entries, err := store.AuditLog(t.Context(), 10)
	if err != nil {
		t.Fatalf("AuditLog() failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Repository != "snapcrafters/example" || entries[0].PRNumber != "42" || entries[0].ErrorCode != "push_failed" || entries[0].Reason != "push rejected" {
		t.Fatalf("audit entries=%#v", entries)
	}
}

func TestCreateDocumentDoesNotMutateEarlierDocument(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	first, err := store.CreateDocument(t.Context(), "classification", "same-key", map[string]any{"class": "first"})
	if err != nil {
		t.Fatalf("CreateDocument(first) failed: %v", err)
	}
	second, err := store.CreateDocument(t.Context(), "classification", "same-key", map[string]any{"class": "second"})
	if err != nil {
		t.Fatalf("CreateDocument(second) failed: %v", err)
	}
	if first == second {
		t.Fatalf("immutable document references are equal: %q", first)
	}
	value := map[string]any{}
	if err := store.ReadDocument(t.Context(), first, &value); err != nil {
		t.Fatalf("ReadDocument(first) failed: %v", err)
	}
	if value["class"] != "first" {
		t.Fatalf("first document class=%v, want first", value["class"])
	}
}

func TestLegacyJSONIsImportedOnce(t *testing.T) {
	root := t.TempDir()
	observationPath := filepath.Join(root, "observations", "observation-1.json")
	if err := os.MkdirAll(filepath.Dir(observationPath), 0o750); err != nil {
		t.Fatalf("create legacy directory: %v", err)
	}
	payload, err := json.Marshal(map[string]any{"collected_at": "2026-09-03T00:00:00Z", "repository_source": "source"})
	if err != nil {
		t.Fatalf("marshal legacy observation: %v", err)
	}
	if err := os.WriteFile(observationPath, payload, 0o600); err != nil {
		t.Fatalf("write legacy observation: %v", err)
	}
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() with legacy state failed: %v", err)
	}
	var observation map[string]any
	if _, err := store.LatestDocument(t.Context(), "observation", &observation); err != nil {
		t.Fatalf("read imported observation: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close imported store: %v", err)
	}
	store, err = New(root)
	if err != nil {
		t.Fatalf("reopen imported store: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM documents WHERE kind='observation'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("imported observation count=%d err=%v", count, err)
	}
}

func TestPersistedSnapshotMigratesToSuccessfulCycle(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	legacy := snapshot.EmptySnapshot()
	legacy.CollectedAt = "2026-09-03T00:00:00Z"
	legacy.Repositories = []string{"snapcrafters/example"}
	legacy.Classifications = []snapshot.Classification{{Repository: "snapcrafters/example", Class: "test"}}
	legacy.Actions = []snapshot.Action{{Repository: "snapcrafters/example", Action: "notify", Status: "planned"}}
	if _, err := store.SaveDocument(t.Context(), "snapshot", "legacy", legacy); err != nil {
		t.Fatalf("SaveDocument(snapshot) failed: %v", err)
	}
	if _, err := store.db.ExecContext(t.Context(), `DELETE FROM schema_migrations WHERE version=?`, snapshotCycleMigrationVersion); err != nil {
		t.Fatalf("reset snapshot migration marker: %v", err)
	}
	if err := store.migrateSnapshotCycles(t.Context()); err != nil {
		t.Fatalf("migrateSnapshotCycles() failed: %v", err)
	}
	current, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if len(current.Repositories) != 1 || len(current.Classifications) != 1 || len(current.Actions) != 1 {
		t.Fatalf("migrated snapshot=%#v", current)
	}
}

func TestConcurrentAuditWrites(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	var group sync.WaitGroup
	errorsFound := make(chan error, 20)
	for index := 0; index < 20; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := store.AppendAudit(t.Context(), map[string]any{"repo": "snapcrafters/example", "action": "rerun", "mode": "dry-run", "status": "planned"})
			errorsFound <- err
		}()
	}
	group.Wait()
	close(errorsFound)
	for err := range errorsFound {
		if err != nil {
			t.Fatalf("concurrent AppendAudit() failed: %v", err)
		}
	}
	entries, err := store.AuditLog(t.Context(), 100)
	if err != nil || len(entries) != 20 {
		t.Fatalf("audit entries=%d err=%v", len(entries), err)
	}
}

func TestCyclesWithSameCollectedAtDoNotOverwrite(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	observation := snapshot.Observation{SchemaVersion: 3, CollectedAt: "2026-09-01T00:00:00Z", RepositorySource: snapshot.RepositorySource}
	reference, err := store.SaveDocument(t.Context(), "observation", "same-time", observation)
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}
	references := make([]string, 0, 2)
	for index := 0; index < 2; index++ {
		cycleID, err := store.BeginCycle(t.Context(), observation.CollectedAt)
		if err != nil {
			t.Fatalf("BeginCycle(%d) failed: %v", index, err)
		}
		cycleReference, err := store.CompleteCycle(t.Context(), CycleCompletion{CycleID: cycleID, CollectedAt: observation.CollectedAt, ObservationReference: reference})
		if err != nil {
			t.Fatalf("CompleteCycle(%d) failed: %v", index, err)
		}
		references = append(references, cycleReference)
	}
	if references[0] == references[1] {
		t.Fatalf("same-second cycles collided: %s", references[0])
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM monitor_cycles WHERE status='succeeded'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("successful cycle count=%d err=%v", count, err)
	}
}

func TestEmptyStore(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	_, err = store.LatestCycleSnapshot(t.Context())
	if !errors.Is(err, snapshot.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}

func TestFailedCycleDoesNotReplaceLatestSuccessfulCycle(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	observation := snapshot.Observation{SchemaVersion: 3, CollectedAt: "2026-09-01T00:00:00Z", RepositorySource: snapshot.RepositorySource}
	reference, err := store.SaveDocument(t.Context(), "observation", "last-good", observation)
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}
	successID, err := store.BeginCycle(t.Context(), observation.CollectedAt)
	if err != nil {
		t.Fatalf("BeginCycle(success) failed: %v", err)
	}
	if _, err := store.CompleteCycle(t.Context(), CycleCompletion{CycleID: successID, CollectedAt: observation.CollectedAt, ObservationReference: reference}); err != nil {
		t.Fatalf("CompleteCycle() failed: %v", err)
	}
	failedID, err := store.BeginCycle(t.Context(), "2026-09-02T00:00:00Z")
	if err != nil {
		t.Fatalf("BeginCycle(failure) failed: %v", err)
	}
	if err := store.FailCycle(t.Context(), failedID, errors.New("collection failed")); err != nil {
		t.Fatalf("FailCycle() failed: %v", err)
	}
	latest, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if latest.CollectedAt != observation.CollectedAt {
		t.Fatalf("latest collected_at=%q, want %q", latest.CollectedAt, observation.CollectedAt)
	}
}
