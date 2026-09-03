package state

import (
	"context"
	"fmt"
	"strings"
)

const classificationDispositionMigrationVersion = 4

func (s *Store) migrateClassificationDispositions(ctx context.Context) error {
	var applied int
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=?)`,
		classificationDispositionMigrationVersion).Scan(&applied); err != nil {
		return fmt.Errorf("check classification disposition migration: %w", err)
	}
	if applied != 0 {
		return nil
	}
	var schema string
	if err := s.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='classifications'`).Scan(&schema); err != nil {
		return fmt.Errorf("inspect classifications schema: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin classification disposition migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.
	if !strings.Contains(schema, "'blocked'") {
		for _, statement := range []string{
			`CREATE TABLE classifications_with_blocked (
				id TEXT PRIMARY KEY,
				finding_id TEXT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
				repository TEXT NOT NULL,
				revision INTEGER NOT NULL,
				classifier_id TEXT NOT NULL,
				disposition TEXT NOT NULL CHECK(disposition IN ('transient', 'non-transient', 'blocked', 'unknown')),
				confidence REAL NOT NULL CHECK(confidence >= 0 AND confidence <= 1),
				summary TEXT NOT NULL,
				evidence TEXT NOT NULL CHECK(json_valid(evidence)),
				authoritative INTEGER NOT NULL CHECK(authoritative IN (0, 1)),
				created_at TEXT NOT NULL,
				UNIQUE(finding_id, revision)
			)`,
			`INSERT INTO classifications_with_blocked SELECT * FROM classifications`,
			`DROP TABLE classifications`,
			`ALTER TABLE classifications_with_blocked RENAME TO classifications`,
			`CREATE INDEX classifications_finding_revision ON classifications(finding_id, revision DESC)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("expand classification dispositions: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
		classificationDispositionMigrationVersion, now()); err != nil {
		return fmt.Errorf("record classification disposition migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit classification disposition migration: %w", err)
	}
	return nil
}
