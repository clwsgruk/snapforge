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

func TestSaveAndLoadLatestSnapshot(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	first := snapshot.EmptySnapshot()
	first.CollectedAt = "2026-09-01T00:00:00Z"
	second := snapshot.EmptySnapshot()
	second.CollectedAt = "2026-09-02T00:00:00Z"
	for _, snapshot := range []snapshot.Snapshot{first, second} {
		if _, err := store.SaveSnapshot(t.Context(), snapshot); err != nil {
			t.Fatalf("SaveSnapshot() failed: %v", err)
		}
	}
	latest, err := store.LatestSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestSnapshot() failed: %v", err)
	}
	if latest.CollectedAt != second.CollectedAt {
		t.Fatalf("latest=%s", latest.CollectedAt)
	}
}

func TestConfigurationAndAuditAreStructured(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()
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
	defer func() { _ = store.Close() }()
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM documents WHERE kind='observation'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("imported observation count=%d err=%v", count, err)
	}
}

func TestConcurrentAuditWrites(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()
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

func TestSaveSameCollectedAtDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-01T00:00:00Z"
	first, err := store.SaveSnapshot(t.Context(), snapshot)
	if err != nil {
		t.Fatalf("first SaveSnapshot() failed: %v", err)
	}
	second, err := store.SaveSnapshot(t.Context(), snapshot)
	if err != nil {
		t.Fatalf("second SaveSnapshot() failed: %v", err)
	}
	if first == second {
		t.Fatalf("same-second snapshots collided: %s", first)
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM documents WHERE kind='snapshot'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("snapshot document count=%d err=%v", count, err)
	}
}
func TestEmptyStore(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	_, err = store.LatestSnapshot(t.Context())
	if !errors.Is(err, snapshot.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
