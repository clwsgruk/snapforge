package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
)

var (
	errNoRetainedArtifacts = errors.New("cannot pin an execution with no retained artifacts")
	errArtifactNotFound    = errors.New("artifact not found")
)

// RecordArtifact persists metadata for a content-addressed artifact.
func (s *Store) RecordArtifact(ctx context.Context, record artifact.Record) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin artifact metadata: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after commit.

	_, err = tx.ExecContext(ctx, `INSERT INTO artifacts(reference, execution_id, repository, kind, sha256, size, path, created_at, expires_at, pinned)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(reference) DO UPDATE SET expires_at=CASE WHEN artifacts.expires_at='' OR excluded.expires_at='' THEN '' ELSE max(artifacts.expires_at, excluded.expires_at) END,
		pinned=max(artifacts.pinned, excluded.pinned)`, record.Reference, record.ExecutionID, record.Repository, record.Kind, record.SHA256,
		record.Size, record.Path, formatTimestamp(record.CreatedAt), formatTimestamp(record.ExpiresAt), record.Pinned)
	if err != nil {
		return fmt.Errorf("record artifact: %w", err)
	}

	_, execContextErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO artifact_links(reference, execution_id, repository, kind, created_at)
		VALUES(?, ?, ?, ?, ?)`, record.Reference, record.ExecutionID, record.Repository, record.Kind, formatTimestamp(record.CreatedAt))
	if execContextErr != nil {
		return fmt.Errorf("link artifact to execution: %w", execContextErr)
	}

	_, execContextErr2 := tx.ExecContext(ctx, `INSERT INTO artifact_retention(reference, execution_id, kind, expires_at, pinned)
		VALUES(?, ?, ?, ?, ?) ON CONFLICT(reference, execution_id, kind) DO UPDATE SET
		expires_at=CASE WHEN artifact_retention.expires_at='' OR excluded.expires_at='' THEN '' ELSE max(artifact_retention.expires_at, excluded.expires_at) END,
		pinned=max(artifact_retention.pinned, excluded.pinned)`, record.Reference, record.ExecutionID, record.Kind, formatTimestamp(record.ExpiresAt), record.Pinned)
	if execContextErr2 != nil {
		return fmt.Errorf("record artifact retention: %w", execContextErr2)
	}

	return tx.Commit()
}

// Artifact returns metadata for one reference.
func (s *Store) Artifact(ctx context.Context, reference string) (artifact.Record, error) {
	return scanArtifact(s.db.QueryRowContext(ctx, artifactSelect+` WHERE reference=?`, reference))
}

// ArtifactUsage returns the total number of bytes referenced by artifact metadata.
func (s *Store) ArtifactUsage(ctx context.Context) (int64, error) {
	var size int64

	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM artifacts`).Scan(&size)

	return size, err
}

// ExpiredArtifacts returns unpinned records whose retention has elapsed.
func (s *Store) ExpiredArtifacts(ctx context.Context, before time.Time, limit int) ([]artifact.Record, error) {
	return s.queryArtifacts(ctx, ` WHERE pinned=0 AND expires_at<>'' AND expires_at<=? ORDER BY expires_at, created_at LIMIT ?`, formatTimestamp(before), limit)
}

// OldestUnpinnedArtifacts returns quota-cleanup candidates oldest first.
func (s *Store) OldestUnpinnedArtifacts(ctx context.Context, limit int) ([]artifact.Record, error) {
	return s.queryArtifacts(ctx, ` WHERE pinned=0 ORDER BY created_at LIMIT ?`, limit)
}

// DeleteArtifact deletes metadata after its corresponding file is removed.
func (s *Store) DeleteArtifact(ctx context.Context, reference string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM artifacts WHERE reference=?`, reference)

	return err
}

// SetExecutionArtifactRetention changes one execution's lifecycle policy.
// A shared blob stays pinned while any linked execution pins it, and otherwise
// keeps the longest retention deadline (an empty deadline means indefinite).
func (s *Store) SetExecutionArtifactRetention(ctx context.Context, executionID string, pinned bool, expiresAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin artifact retention update: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Harmless after commit.

	updated, err := tx.ExecContext(ctx, `UPDATE artifact_retention SET pinned=?, expires_at=? WHERE execution_id=?`, pinned, formatTimestamp(expiresAt), executionID)
	if err != nil {
		return fmt.Errorf("update execution artifact retention: %w", err)
	}

	count, err := updated.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect updated artifact retention: %w", err)
	}

	if pinned && count == 0 {
		return errNoRetainedArtifacts
	}

	_, execContextErr := tx.ExecContext(ctx, `UPDATE artifacts SET
		pinned=(SELECT max(r.pinned) FROM artifact_retention r WHERE r.reference=artifacts.reference),
		expires_at=CASE WHEN EXISTS(SELECT 1 FROM artifact_retention r WHERE r.reference=artifacts.reference AND r.expires_at='')
			THEN '' ELSE (SELECT max(r.expires_at) FROM artifact_retention r WHERE r.reference=artifacts.reference) END
		WHERE reference IN (SELECT reference FROM artifact_retention WHERE execution_id=?)`, executionID)
	if execContextErr != nil {
		return fmt.Errorf("aggregate shared artifact retention: %w", execContextErr)
	}

	return tx.Commit()
}

func (s *Store) queryArtifacts(ctx context.Context, suffix string, arguments ...any) ([]artifact.Record, error) {
	rows, err := s.db.QueryContext(ctx, artifactSelect+suffix, arguments...)
	if err != nil {
		return nil, fmt.Errorf("query artifacts: %w", err)
	}
	defer func() { _ = rows.Close() }() // Results are copied before return.

	result := []artifact.Record{}

	for rows.Next() {
		record, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}

		result = append(result, record)
	}

	return result, rows.Err()
}

const artifactSelect = `SELECT reference, execution_id, repository, kind, sha256, size, path, created_at, expires_at, pinned FROM artifacts`

type rowScanner interface{ Scan(...any) error }

func scanArtifact(row rowScanner) (artifact.Record, error) {
	var (
		record           artifact.Record
		created, expires string
		pinned           int
	)

	err := row.Scan(&record.Reference, &record.ExecutionID, &record.Repository, &record.Kind, &record.SHA256, &record.Size, &record.Path, &created, &expires, &pinned)
	if errors.Is(err, sql.ErrNoRows) {
		return artifact.Record{}, errArtifactNotFound
	}

	if err != nil {
		return artifact.Record{}, fmt.Errorf("scan artifact: %w", err)
	}

	record.Pinned = pinned != 0

	record.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err == nil && expires != "" {
		record.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	}

	return record, err
}

func formatTimestamp(value time.Time) string {
	if value.IsZero() {
		return ""
	}

	return value.UTC().Format(time.RFC3339Nano)
}
