package state

import "context"

// HasClassifierAttempt reports whether the entire historical attempt was acquired
// and committed. One complete job does not imply that sibling jobs were collected.
func (s *Store) HasClassifierAttempt(ctx context.Context, repository string, runID int64, attempt int, policy string) (bool, error) {
	var found bool

	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM analytics_completed_attempts
			WHERE repository=? AND run_id=? AND run_attempt=? AND policy_revision=?
		)`, repository, runID, attempt, policy).Scan(&found)

	return found, err
}

// CompleteClassifierAttempt checkpoints acquisition only after all evaluations
// were persisted. A crash before this write causes an idempotent replay.
func (s *Store) CompleteClassifierAttempt(ctx context.Context, repository string, runID int64, attempt int, policy string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO analytics_completed_attempts
			(repository, run_id, run_attempt, policy_revision)
		VALUES (?, ?, ?, ?)`, repository, runID, attempt, policy)

	return err
}
