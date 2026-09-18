package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestConfigurationOverridesAreRevisionedAndClearable(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	revision, values, err := store.ConfigurationOverrides(t.Context())
	if err != nil {
		t.Fatalf("read empty configuration overrides: %v", err)
	}

	if revision != 0 || len(values) != 0 {
		t.Fatalf("initial overrides = %d, %v", revision, values)
	}

	revision, err = store.UpdateConfigurationOverrides(t.Context(), 0, map[string]json.RawMessage{"notification-user": json.RawMessage(`"operator"`)})
	if err != nil {
		t.Fatalf("save configuration override: %v", err)
	}

	_, updateConfigurationOverridesErr := store.UpdateConfigurationOverrides(t.Context(), 0, map[string]json.RawMessage{})
	if !errors.Is(updateConfigurationOverridesErr, ErrConflict) {
		t.Fatalf("stale override update error = %v, want conflict", updateConfigurationOverridesErr)
	}

	revision, err = store.UpdateConfigurationOverrides(t.Context(), revision, map[string]json.RawMessage{"notification-user": json.RawMessage("null")})
	if err != nil {
		t.Fatalf("clear configuration override: %v", err)
	}

	_, values, err = store.ConfigurationOverrides(t.Context())
	if err != nil {
		t.Fatalf("read cleared configuration overrides: %v", err)
	}

	if revision != 2 || len(values) != 0 {
		t.Fatalf("cleared overrides = %d, %v", revision, values)
	}
}

func TestConfigurationAndAuditAreStructured(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"write-actions": false})
	if saveConfigurationErr != nil {
		t.Fatalf("SaveConfiguration() failed: %v", saveConfigurationErr)
	}

	configuration, err := store.Configuration(t.Context())
	if err != nil {
		t.Fatalf("Configuration() failed: %v", err)
	}

	if string(configuration["write-actions"]) != "false" {
		t.Fatalf("configuration=%v", configuration)
	}

	record := map[string]any{"recorded_at": "2026-09-03T00:00:00Z", "repo": "snapcrafters/example", "action": "workflow-filename-pr", "mode": "write-actions", "status": "failed", "dedupe_key": "key", "url": "https://github.com/snapcrafters/example/pull/42", "pr_number": 42, "error_code": "push_failed", "reason": "push rejected"}

	_, appendAuditErr := store.AppendAudit(t.Context(), record)
	if appendAuditErr != nil {
		t.Fatalf("AppendAudit() failed: %v", appendAuditErr)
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
	defer func() { _ = store.Close() }()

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

	readDocumentErr := store.ReadDocument(t.Context(), first, &value)
	if readDocumentErr != nil {
		t.Fatalf("ReadDocument(first) failed: %v", readDocumentErr)
	}

	if value["class"] != "first" {
		t.Fatalf("first document class=%v, want first", value["class"])
	}
}

func TestReadDocumentRejectsFilesystemReferences(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	readDocumentErr := store.ReadDocument(t.Context(), "/tmp/observation.json", &map[string]any{})
	if readDocumentErr == nil {
		t.Fatal("ReadDocument() accepted a filesystem reference")
	}
}

func TestLegacyStateFilesAreIgnored(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "inventory.json")

	writeFileErr := os.WriteFile(path, []byte(`{"repositories":["legacy"]}`), 0o600)
	if writeFileErr != nil {
		t.Fatalf("write legacy state: %v", writeFileErr)
	}

	store, err := New(root)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	defer func() { _ = store.Close() }()

	var count int

	scanErr := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM documents`).Scan(&count)
	if scanErr != nil {
		t.Fatalf("count documents: %v", scanErr)
	}

	if count != 0 {
		t.Fatalf("imported %d legacy documents", count)
	}
}

func TestCurrentSchemaHasNoMigrationOrCycleTables(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	var count int

	scanErr := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('schema_migrations', 'monitor_cycles', 'cycle_documents')`).Scan(&count)
	if scanErr != nil {
		t.Fatalf("inspect schema: %v", scanErr)
	}

	if count != 0 {
		t.Fatalf("found %d legacy schema tables", count)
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

	for range 20 {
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

func TestEmptyStore(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	_, err = store.LatestSnapshot(t.Context())
	if !errors.Is(err, snapshot.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
