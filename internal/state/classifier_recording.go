package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

var errInvalidEvaluationIdentity = errors.New("classifier evaluation requires immutable identity and time")

// RecordClassifierEvaluations atomically projects a resolved assessment. Stable
// IDs make workflow retries idempotent. The first successful assessment in each
// live/history scope is canonical, including incomplete or unmatched evidence.
func (s *Store) RecordClassifierEvaluations(ctx context.Context, values []classifierstats.Evaluation) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin classifier recording: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Harmless after commit.

	for _, e := range values {
		if e.ID == "" || e.Attempt.ID == "" || e.Attempt.Repository == "" || e.RecordedAt == "" {
			return errInvalidEvaluationIdentity
		}

		failedAt, err := classifierstats.NormalizeTimestamp(e.Attempt.FailedAt)
		if err != nil {
			return fmt.Errorf("normalize failure timestamp: %w", err)
		}

		recordedAt, err := classifierstats.NormalizeTimestamp(e.RecordedAt)
		if err != nil {
			return fmt.Errorf("normalize assessment timestamp: %w", err)
		}

		e.Attempt.FailedAt = failedAt
		e.RecordedAt = recordedAt

		a, err := json.Marshal(e.Attempt)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO failure_attempts(id, repository, failed_at, payload)
			VALUES (?, ?, ?, ?)`,
			e.Attempt.ID, e.Attempt.Repository, e.Attempt.FailedAt, string(a))
		if err != nil {
			return err
		}

		matches, input := e.Matches, e.Input
		e.Matches = nil
		e.Input = nil

		payload, err := json.Marshal(e)
		if err != nil {
			return err
		}

		if len(input) == 0 {
			input = json.RawMessage(`null`)
		}

		scope := "live"
		if e.Origin == "historical-replay" {
			scope = "historical-replay"
		}

		canonical := e.Status == "ok" && e.Attempt.JobID != ""

		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO classifier_evaluations
   (id,attempt_id,origin,scope,canonical,status,complete,excluded_reason,recorded_at,policy_revision,payload,input,input_expired)
   VALUES(?,?,?,?,? AND NOT EXISTS(SELECT 1 FROM classifier_evaluations WHERE attempt_id=? AND scope=? AND canonical=1),?,?,?,?,?,?,?,?)`,
			e.ID, e.Attempt.ID, e.Origin, scope, canonical, e.Attempt.ID, scope,
			e.Status, e.Complete, e.ExcludedReason, e.RecordedAt, e.PolicyRevision,
			string(payload), string(input), e.InputExpired)
		if err != nil {
			return fmt.Errorf("insert classifier evaluation: %w", err)
		}

		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}

		if inserted == 0 {
			continue
		}

		if e.Status != "ok" {
			continue
		}

		for _, m := range matches {
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(ctx, `
				INSERT INTO classifier_matches
					(evaluation_id, classifier, family, producer, disposition, role, payload)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				e.ID, m.Classifier, m.Family, m.Producer, m.Disposition, m.Role, string(data))
			if err != nil {
				return fmt.Errorf("insert classifier match: %w", err)
			}
		}
	}

	return tx.Commit()
}

// ClassifierCoverage returns persisted history and migration progress.
func (s *Store) ClassifierCoverage(ctx context.Context) ([]classifierstats.Coverage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT payload FROM analytics_ingestion ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []classifierstats.Coverage{}

	for rows.Next() {
		var c classifierstats.Coverage

		scanErr := rows.Scan(&jsonScanner{&c})
		if scanErr != nil {
			return nil, scanErr
		}

		result = append(result, c)
	}

	return result, rows.Err()
}

// SaveClassifierCoverage advances a cursor only after its caller persisted the
// corresponding batch. A partial status exposes failures without claiming census.
func (s *Store) SaveClassifierCoverage(ctx context.Context, c classifierstats.Coverage) error {
	c.UpdatedAt = now()

	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO analytics_ingestion(key,payload) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET payload=excluded.payload`, c.Key, string(payload))

	return err
}

// ClassificationCheckpoint recovers an already resolved assessment before a
// projection retry, avoiding another agent call after successful resolution.
func (s *Store) ClassificationCheckpoint(ctx context.Context, key string, target any) (string, error) {
	var (
		id      int64
		payload string
	)

	err := s.db.QueryRowContext(ctx, `SELECT id,payload FROM documents WHERE kind='classification-evidence' AND document_key=?`, key).Scan(&id, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoDocument
	}

	if err != nil {
		return "", err
	}

	err = json.Unmarshal([]byte(payload), target)
	if err != nil {
		return "", err
	}

	return documentReference(id), nil
}

// SaveClassificationCheckpoint inserts once and reloads the committed value, so
// concurrent/replayed callers use the same assessment as the durable outbox.
func (s *Store) SaveClassificationCheckpoint(ctx context.Context, key string, value, target any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO documents(kind, document_key, created_at, updated_at, payload)
		VALUES ('classification-evidence', ?, ?, ?, ?)`, key, now(), now(), string(payload))
	if err != nil {
		return "", err
	}

	return s.ClassificationCheckpoint(ctx, key, target)
}
