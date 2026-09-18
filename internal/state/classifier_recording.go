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

	for _, evaluation := range values {
		if err := recordClassifierEvaluation(ctx, tx, evaluation); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// recordClassifierEvaluation projects one assessment inside the caller's batch
// transaction. Repeated IDs leave the existing assessment and matches unchanged.
func recordClassifierEvaluation(ctx context.Context, tx *sql.Tx, evaluation classifierstats.Evaluation) error {
	if evaluation.ID == "" || evaluation.Attempt.ID == "" || evaluation.Attempt.Repository == "" || evaluation.RecordedAt == "" {
		return errInvalidEvaluationIdentity
	}

	failedAt, err := classifierstats.NormalizeTimestamp(evaluation.Attempt.FailedAt)
	if err != nil {
		return fmt.Errorf("normalize failure timestamp: %w", err)
	}

	recordedAt, err := classifierstats.NormalizeTimestamp(evaluation.RecordedAt)
	if err != nil {
		return fmt.Errorf("normalize assessment timestamp: %w", err)
	}

	evaluation.Attempt.FailedAt = failedAt
	evaluation.RecordedAt = recordedAt

	attemptPayload, err := json.Marshal(evaluation.Attempt)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO failure_attempts(id, repository, failed_at, payload)
		VALUES (?, ?, ?, ?)`,
		evaluation.Attempt.ID, evaluation.Attempt.Repository, evaluation.Attempt.FailedAt, string(attemptPayload))
	if err != nil {
		return err
	}

	matches, input := evaluation.Matches, evaluation.Input
	evaluation.Matches = nil
	evaluation.Input = nil

	payload, err := json.Marshal(evaluation)
	if err != nil {
		return err
	}

	if len(input) == 0 {
		input = json.RawMessage(`null`)
	}

	scope := "live"
	if evaluation.Origin == "historical-replay" {
		scope = "historical-replay"
	}

	canonical := evaluation.Status == "ok" && evaluation.Attempt.JobID != ""

	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO classifier_evaluations
   (id,attempt_id,origin,scope,canonical,status,complete,excluded_reason,recorded_at,policy_revision,payload,input,input_expired)
   VALUES(?,?,?,?,? AND NOT EXISTS(SELECT 1 FROM classifier_evaluations WHERE attempt_id=? AND scope=? AND canonical=1),?,?,?,?,?,?,?,?)`,
		evaluation.ID, evaluation.Attempt.ID, evaluation.Origin, scope, canonical, evaluation.Attempt.ID, scope,
		evaluation.Status, evaluation.Complete, evaluation.ExcludedReason, evaluation.RecordedAt, evaluation.PolicyRevision,
		string(payload), string(input), evaluation.InputExpired)
	if err != nil {
		return fmt.Errorf("insert classifier evaluation: %w", err)
	}

	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if inserted == 0 {
		return nil
	}

	if evaluation.Status != "ok" {
		return nil
	}

	for _, match := range matches {
		data, err := json.Marshal(match)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO classifier_matches
				(evaluation_id, classifier, family, producer, disposition, role, payload)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			evaluation.ID, match.Classifier, match.Family, match.Producer, match.Disposition, match.Role, string(data))
		if err != nil {
			return fmt.Errorf("insert classifier match: %w", err)
		}
	}

	return nil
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
