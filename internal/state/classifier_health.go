package state

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

func (s *Store) classifierHealth(ctx context.Context, query classifierstats.Query) (classifierstats.Health, error) {
	result := classifierstats.Health{RecentErrors: []classifierstats.Evaluation{}}
	from, _ := classifierstats.NormalizeTimestamp(query.From)
	to, _ := classifierstats.NormalizeTimestamp(query.To)
	terms := []string{"e.sequence<=?", "a.failed_at>=?", "a.failed_at<?"}

	args := []any{query.AsOf, from, to}
	if query.Repository != "" {
		terms = append(terms, "a.repository=?")
		args = append(args, query.Repository)
	}

	if query.Origin == "" {
		terms = append(terms, "e.origin IN ('live','backfill')")
	} else if query.Origin != "all" {
		terms = append(terms, "e.origin=?")
		args = append(args, query.Origin)
	}

	population := ` FROM classifier_evaluations e JOIN failure_attempts a ON a.id=e.attempt_id
		WHERE ` + strings.Join(terms, " AND ")

	err := s.db.QueryRowContext(ctx, `SELECT
		COUNT(DISTINCT CASE WHEN e.canonical=1 AND e.excluded_reason='' AND NOT EXISTS (
			SELECT 1 FROM classifier_matches m WHERE m.evaluation_id=e.id) THEN a.id END),
		COUNT(DISTINCT CASE WHEN e.canonical=1 AND e.excluded_reason<>'' THEN a.id END),
		COUNT(CASE WHEN e.status='error' THEN 1 END)`+population, args...).Scan(
		&result.UnmatchedJobs, &result.ExcludedJobs, &result.FailedEvaluations,
	)
	if err != nil {
		return result, err
	}

	rows, err := s.db.QueryContext(ctx, `SELECT e.payload`+population+
		` AND e.status='error' ORDER BY e.sequence DESC LIMIT 20`, args...)
	if err != nil {
		return result, err
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	for rows.Next() {
		var evaluation classifierstats.Evaluation

		scanErr := rows.Scan(&jsonScanner{&evaluation})
		if scanErr != nil {
			return result, scanErr
		}

		result.RecentErrors = append(result.RecentErrors, evaluation)
	}

	return result, rows.Err()
}
