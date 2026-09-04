package state

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

func TestClassificationDispositionMigrationPreservesRowsAndAcceptsBlocked(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() }) // TempDir cleanup remains authoritative for this test database.
	finding := harness.Finding{
		ID: "finding-1", Repository: "snapcrafters/example", Kind: "failed-run",
		Fingerprint: "failed-run:test:abc", ObservationRef: "db://documents/1",
	}
	if err := store.UpsertFinding(t.Context(), finding); err != nil {
		t.Fatalf("UpsertFinding() failed: %v", err)
	}
	for _, statement := range []string{
		`DROP TABLE classifications`,
		`CREATE TABLE classifications (
			id TEXT PRIMARY KEY,
			finding_id TEXT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
			repository TEXT NOT NULL,
			revision INTEGER NOT NULL,
			classifier_id TEXT NOT NULL,
			disposition TEXT NOT NULL CHECK(disposition IN ('transient', 'non-transient', 'unknown')),
			confidence REAL NOT NULL CHECK(confidence >= 0 AND confidence <= 1),
			summary TEXT NOT NULL,
			evidence TEXT NOT NULL CHECK(json_valid(evidence)),
			authoritative INTEGER NOT NULL CHECK(authoritative IN (0, 1)),
			created_at TEXT NOT NULL,
			UNIQUE(finding_id, revision)
		)`,
		`INSERT INTO classifications VALUES('classification-old', 'finding-1', 'snapcrafters/example', 1,
			'test', 'non-transient', 1, 'preserve me', '[]', 1, '2026-09-03T00:00:00Z')`,
		`DELETE FROM schema_migrations WHERE version=4`,
	} {
		if _, err := store.db.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("prepare old classifications schema with %q: %v", statement, err)
		}
	}
	if err := store.migrateClassificationDispositions(t.Context()); err != nil {
		t.Fatalf("migrateClassificationDispositions() failed: %v", err)
	}
	items, err := store.Classifications(t.Context(), finding.ID, 10)
	if err != nil || len(items) != 1 || items[0].Summary != "preserve me" {
		t.Fatalf("Classifications() = %#v, %v, want preserved row", items, err)
	}
	blocked := harness.Classification{
		ID: "classification-blocked", FindingID: finding.ID, Repository: finding.Repository,
		ClassifierID: "unsupported-snapcraft-base", Disposition: harness.Blocked, Confidence: 1, Summary: "blocked",
		Evidence: []string{"Base 'core20' is not supported by this version of Snapcraft."}, Authoritative: true,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.AddClassification(t.Context(), blocked); err != nil {
		t.Fatalf("AddClassification(blocked) failed after migration: %v", err)
	}
}
