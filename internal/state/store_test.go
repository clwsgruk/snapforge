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
	store := newTestStore(t)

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
	store := newTestStore(t)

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

	if len(entries) != 1 {
		t.Fatalf("AuditLog() count = %d, want 1", len(entries))
	}

	got := entries[0]
	if got.Repository != "snapcrafters/example" {
		t.Errorf("audit Repository = %q, want snapcrafters/example", got.Repository)
	}

	if got.PRNumber != "42" {
		t.Errorf("audit PRNumber = %q, want 42", got.PRNumber)
	}

	if got.ErrorCode != "push_failed" {
		t.Errorf("audit ErrorCode = %q, want push_failed", got.ErrorCode)
	}

	if got.Reason != "push rejected" {
		t.Errorf("audit Reason = %q, want push rejected", got.Reason)
	}
}

func TestCreateDocumentDoesNotMutateEarlierDocument(t *testing.T) {
	store := newTestStore(t)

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

func TestReadDocumentRejectsInvalidReferences(t *testing.T) {
	store := newTestStore(t)

	tests := []struct {
		name      string
		reference string
	}{
		{name: "filesystem path", reference: "/tmp/observation.json"},
		{name: "wrong scheme", reference: "file://documents/1"},
		{name: "non numeric ID", reference: "db://documents/example"},
		{name: "zero ID", reference: "db://documents/0"},
		{name: "negative ID", reference: "db://documents/-1"},
		{name: "missing ID", reference: "db://documents/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := store.ReadDocument(t.Context(), tc.reference, &map[string]any{})
			if !errors.Is(err, errInvalidDocumentReference) {
				t.Errorf("ReadDocument(%q) error = %v, want invalid document reference", tc.reference, err)
			}
		})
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
	store := newTestStore(t)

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
	store := newTestStore(t)

	var group sync.WaitGroup

	errorsFound := make(chan error, 20)

	for range 20 {
		group.Go(func() {
			_, err := store.AppendAudit(t.Context(), map[string]any{"repo": "snapcrafters/example", "action": "rerun", "mode": "dry-run", "status": "planned"})
			errorsFound <- err
		})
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
	store := newTestStore(t)

	_, err := store.LatestSnapshot(t.Context())
	if !errors.Is(err, snapshot.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
