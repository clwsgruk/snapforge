package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

const classifierJoin = ` FROM classifier_matches m JOIN classifier_evaluations e ON e.id=m.evaluation_id JOIN failure_attempts a ON a.id=e.attempt_id `

func normalizeClassifierQuery(q classifierstats.Query) (classifierstats.Query, error) {
	from, err := classifierstats.NormalizeTimestamp(q.From)
	if err != nil {
		return q, fmt.Errorf("normalize classifier query From: %w", err)
	}

	to, err := classifierstats.NormalizeTimestamp(q.To)
	if err != nil {
		return q, fmt.Errorf("normalize classifier query To: %w", err)
	}

	q.From, q.To = from, to

	return q, nil
}

// classifierWhere receives bounds normalized by the public query boundary.
func classifierWhere(q classifierstats.Query) (string, []any) {
	terms := []string{"e.canonical=1", "e.status='ok'", "e.excluded_reason=''", "e.sequence<=?", "a.failed_at>=?", "a.failed_at<?"}

	args := []any{q.AsOf, q.From, q.To}
	if q.Origin == "" {
		terms = append(terms, "e.origin IN ('live','backfill')")
	} else if q.Origin != "all" {
		terms = append(terms, "e.origin=?")
		args = append(args, q.Origin)
	}

	if q.Producer == "" {
		q.Producer = "deterministic"
	}

	filters := []struct{ column, value string }{
		{column: "a.repository", value: q.Repository},
		{column: "m.classifier", value: q.Classifier},
		{column: "m.disposition", value: q.Disposition},
		{column: "m.role", value: q.Role},
		{column: "m.producer", value: q.Producer},
	}
	for _, filter := range filters {
		if filter.value != "" && filter.value != "all" {
			terms = append(terms, filter.column+"=?")
			args = append(args, filter.value)
		}
	}

	return " WHERE " + strings.Join(terms, " AND "), args
}

// ClassifierWatermark pins overview and pages to the same committed population.
func (s *Store) ClassifierWatermark(ctx context.Context) (int64, error) {
	var n int64

	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0) FROM classifier_evaluations`).Scan(&n)

	return n, err
}

// ClassifierPage uses an indexed ID cursor; repeated evidence lines never produce
// duplicate rows because a match is unique within an evaluation. Invalid time
// bounds return a contextual parse error before querying persisted state.
func (s *Store) ClassifierPage(ctx context.Context, q classifierstats.Query) (classifierstats.Page, error) {
	q, err := normalizeClassifierQuery(q)
	if err != nil {
		return classifierstats.Page{}, err
	}

	result := classifierstats.Page{Items: []classifierstats.Row{}, AsOf: q.AsOf}

	where, args := classifierWhere(q)
	if q.Cursor > 0 {
		where += " AND m.id<?"

		args = append(args, q.Cursor)
	}

	args = append(args, q.Limit+1)

	rows, err := s.db.QueryContext(ctx, `SELECT m.payload, m.id, a.payload, e.id, e.policy_revision, e.origin, e.complete, e.recorded_at`+
		classifierJoin+where+` ORDER BY m.id DESC LIMIT ?`, args...)
	if err != nil {
		return result, err
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	for rows.Next() {
		var r classifierstats.Row

		scanErr := rows.Scan(&jsonScanner{&r.Match}, &r.ID, &jsonScanner{&r.Attempt}, &r.EvaluationID, &r.PolicyRevision, &r.Origin, &r.Complete, &r.RecordedAt)
		if scanErr != nil {
			return result, scanErr
		}

		result.Items = append(result.Items, r)
	}

	err = rows.Err()
	if err != nil {
		return result, err
	}

	if len(result.Items) > q.Limit {
		result.Items = result.Items[:q.Limit]
		result.NextCursor = result.Items[len(result.Items)-1].ID
	}

	return result, nil
}

// ClassifierOverview aggregates in SQLite rather than loading the history into
// memory. Facets omit only their own filter and share all other constraints.
func (s *Store) ClassifierOverview(ctx context.Context, q classifierstats.Query) (classifierstats.Overview, error) {
	q, err := normalizeClassifierQuery(q)
	if err != nil {
		return classifierstats.Overview{}, err
	}

	result := classifierstats.Overview{AsOf: q.AsOf, Days: []classifierstats.Group{}, Classifiers: []classifierstats.Group{}, Policies: []classifierstats.Group{}}
	where, args := classifierWhere(q)

	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT a.id), COUNT(DISTINCT a.repository),
		COUNT(DISTINCT CASE WHEN e.complete=0 THEN a.id END)`+classifierJoin+where, args...).Scan(
		&result.Matches, &result.Jobs, &result.Repositories, &result.Incomplete,
	)
	if err != nil {
		return result, err
	}

	for _, group := range []struct {
		expression string
		target     *[]classifierstats.Group
	}{{"substr(a.failed_at,1,10)", &result.Days}, {"m.classifier", &result.Classifiers}, {"e.policy_revision", &result.Policies}} {
		*group.target, err = s.classifierGroups(ctx, q, group.expression)
		if err != nil {
			return result, err
		}
	}

	repositories := q
	repositories.Repository = ""
	classifiers := q
	classifiers.Classifier = ""

	result.RepositoryFacets, err = s.classifierFacets(ctx, repositories, "a.repository")
	if err != nil {
		return result, err
	}

	result.ClassifierFacets, err = s.classifierFacets(ctx, classifiers, "m.classifier")
	if err != nil {
		return result, err
	}

	result.Coverage, err = s.ClassifierCoverage(ctx)
	if err != nil {
		return result, err
	}

	result.Health, err = s.classifierHealth(ctx, q)

	return result, err
}

func (s *Store) classifierGroups(ctx context.Context, q classifierstats.Query, expression string) ([]classifierstats.Group, error) {
	where, args := classifierWhere(q)

	order := expression
	if expression == "m.classifier" {
		order = "COUNT(*) DESC, m.classifier"
	}

	rows, err := s.db.QueryContext(ctx, `SELECT `+expression+`,COUNT(*),COUNT(DISTINCT a.id)`+classifierJoin+where+` GROUP BY `+expression+` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []classifierstats.Group{}

	for rows.Next() {
		var g classifierstats.Group

		scanErr := rows.Scan(&g.Key, &g.Matches, &g.Jobs)
		if scanErr != nil {
			return nil, scanErr
		}

		result = append(result, g)
	}

	return result, rows.Err()
}

func (s *Store) classifierFacets(ctx context.Context, q classifierstats.Query, column string) ([]string, error) {
	where, args := classifierWhere(q)

	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT `+column+classifierJoin+where+` ORDER BY `+column, args...)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []string{}

	for rows.Next() {
		var v string

		scanErr := rows.Scan(&v)
		if scanErr != nil {
			return nil, scanErr
		}

		result = append(result, v)
	}

	return result, rows.Err()
}

// ClassifierDetail returns redacted input, all sibling diagnoses and history for
// the immutable job attempt. It never follows a finding's mutable observation.
func (s *Store) ClassifierDetail(ctx context.Context, id int64) (classifierstats.Detail, error) {
	result := classifierstats.Detail{MatchID: id, History: []classifierstats.Evaluation{}}

	var input string

	err := s.db.QueryRowContext(ctx, `
		SELECT e.payload, e.input, e.input_expired
		FROM classifier_matches m JOIN classifier_evaluations e ON e.id=m.evaluation_id
		WHERE m.id=?`, id).Scan(&jsonScanner{&result.Evaluation}, &input, &result.Evaluation.InputExpired)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNoDocument
	}

	if err != nil {
		return result, err
	}

	result.Evaluation.Input = []byte(input)

	result.Evaluation.Matches, err = s.classifierMatches(ctx, result.Evaluation.ID)
	if err != nil {
		return result, err
	}

	rows, err := s.db.QueryContext(ctx, `SELECT payload,input_expired FROM classifier_evaluations WHERE attempt_id=? ORDER BY sequence DESC LIMIT 100`, result.Evaluation.Attempt.ID)
	if err != nil {
		return result, err
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	for rows.Next() {
		var e classifierstats.Evaluation

		scanErr := rows.Scan(&jsonScanner{&e}, &e.InputExpired)
		if scanErr != nil {
			return result, scanErr
		}

		result.History = append(result.History, e)
	}

	return result, rows.Err()
}

func (s *Store) classifierMatches(ctx context.Context, id string) ([]classifierstats.Match, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT payload,id FROM classifier_matches WHERE evaluation_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []classifierstats.Match{}

	for rows.Next() {
		var m classifierstats.Match

		scanErr := rows.Scan(&jsonScanner{&m}, &m.ID)
		if scanErr != nil {
			return nil, fmt.Errorf("read classifier match: %w", scanErr)
		}

		result = append(result, m)
	}

	return result, rows.Err()
}
