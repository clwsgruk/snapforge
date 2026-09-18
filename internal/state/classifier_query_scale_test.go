package state

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClassifierQueryAtOneHundredThousandJobs(t *testing.T) {
	store := newTestStore(t)
	// SQL seed keeps this a query test, avoiding 100,000 adapter serializations.
	statements := []string{
		`WITH RECURSIVE numbers(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM numbers WHERE n<100000)
		INSERT INTO failure_attempts(id,repository,failed_at,payload)
		SELECT 'job-'||n, 'snapcrafters/repo-'||(n%100), '2026-09-01T12:00:00.000000000Z',
		json_object('id','job-'||n,'repository','snapcrafters/repo-'||(n%100),'job_id',CAST(n AS TEXT)) FROM numbers`,
		`INSERT INTO classifier_evaluations(id,attempt_id,origin,scope,canonical,status,complete,excluded_reason,recorded_at,policy_revision,payload,input)
		SELECT id,id,'live','live',1,'ok',1,'','2026-09-01T12:01:00.000000000Z','triage-v14','{}','null' FROM failure_attempts`,
		`INSERT INTO classifier_matches(evaluation_id,classifier,family,producer,disposition,role,payload)
		SELECT id,'rule-'||(sequence%20),'test','deterministic','transient','representative','{}' FROM classifier_evaluations`,
	}
	for _, statement := range statements {
		_, execContextErr := store.db.ExecContext(t.Context(), statement)
		if execContextErr != nil {
			t.Fatalf("seed large classifier history: %v", execContextErr)
		}
	}

	query := testClassifierQuery(t, store)
	started := time.Now()

	overview, err := store.ClassifierOverview(t.Context(), query)
	if err != nil || overview.Matches != 100000 || overview.Jobs != 100000 {
		t.Fatalf("large history counts: matches=%d jobs=%d error=%v", overview.Matches, overview.Jobs, err)
	}

	t.Logf("100,000-job overview took %s", time.Since(started))

	query.Classifier = "rule-7"
	where, args := classifierWhere(query)

	rows, err := store.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN SELECT m.id"+classifierJoin+where, args...)
	if err != nil {
		t.Fatalf("explain classifier query: %v", err)
	}

	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	plan := ""

	var planSb52 strings.Builder

	for rows.Next() {
		var (
			id, parent, unused int
			detail             string
		)

		scanErr := rows.Scan(&id, &parent, &unused, &detail)
		if scanErr != nil {
			t.Fatalf("read classifier query plan: %v", scanErr)
		}

		planSb52.WriteString(detail + "\n")
	}

	plan += planSb52.String()

	errErr := rows.Err()
	if errErr != nil {
		t.Fatalf("read classifier query plan rows: %v", errErr)
	}

	if !strings.Contains(plan, "SEARCH m USING INDEX") {
		t.Fatalf("classifier filter did not use an indexed match lookup:\n%s", plan)
	}
}

func TestClassifierTimeBoundariesAndFacets(t *testing.T) {
	store := newTestStore(t)

	for index, timestamp := range []string{
		"2026-09-01T12:00:00Z", "2026-09-01T12:00:00.5Z", "2026-09-01T12:00:01Z",
	} {
		evaluation := testEvaluation(strconv.Itoa(index), strconv.Itoa(index))
		evaluation.Attempt.FailedAt = timestamp
		evaluation.Attempt.Repository = fmt.Sprintf("snapcrafters/repo-%d", index)
		evaluation.Matches[0].Classifier = fmt.Sprintf("rule-%d", index)
		recordEvaluations(t, store, evaluation)
	}

	base := testClassifierQuery(t, store)

	tests := []struct {
		name                 string
		from                 string
		to                   string
		repository           string
		classifier           string
		wantIDs              []string
		wantRepositoryFacets []string
		wantClassifierFacets []string
	}{
		{
			name:                 "inclusive lower exclusive upper boundary",
			from:                 "2026-09-01T12:00:00Z",
			to:                   "2026-09-01T12:00:01Z",
			wantIDs:              []string{"1", "0"},
			wantRepositoryFacets: []string{"snapcrafters/repo-0", "snapcrafters/repo-1"},
			wantClassifierFacets: []string{"rule-0", "rule-1"},
		},
		{
			name:                 "subsecond lower boundary",
			from:                 "2026-09-01T12:00:00.5Z",
			to:                   "2026-09-01T12:00:01Z",
			wantIDs:              []string{"1"},
			wantRepositoryFacets: []string{"snapcrafters/repo-1"},
			wantClassifierFacets: []string{"rule-1"},
		},
		{
			name:                 "repository facet omits its own filter",
			from:                 "2026-09-01T12:00:00Z",
			to:                   "2026-09-01T12:00:01Z",
			repository:           "snapcrafters/repo-0",
			wantIDs:              []string{"0"},
			wantRepositoryFacets: []string{"snapcrafters/repo-0", "snapcrafters/repo-1"},
			wantClassifierFacets: []string{"rule-0"},
		},
		{
			name:                 "classifier facet omits its own filter",
			from:                 "2026-09-01T12:00:00Z",
			to:                   "2026-09-01T12:00:01Z",
			classifier:           "rule-1",
			wantIDs:              []string{"1"},
			wantRepositoryFacets: []string{"snapcrafters/repo-1"},
			wantClassifierFacets: []string{"rule-0", "rule-1"},
		},
		{
			name:                 "repository input is parameterized",
			from:                 "2026-09-01T12:00:00Z",
			to:                   "2026-09-01T12:00:01Z",
			repository:           "' OR 1=1 --",
			wantRepositoryFacets: []string{"snapcrafters/repo-0", "snapcrafters/repo-1"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			query := base
			query.From, query.To = tc.from, tc.to
			query.Repository, query.Classifier = tc.repository, tc.classifier

			overview, err := store.ClassifierOverview(t.Context(), query)
			if err != nil {
				t.Fatalf("ClassifierOverview() failed: %v", err)
			}

			if overview.Matches != len(tc.wantIDs) {
				t.Errorf("Matches = %d, want %d", overview.Matches, len(tc.wantIDs))
			}

			if !slices.Equal(overview.RepositoryFacets, tc.wantRepositoryFacets) {
				t.Errorf("RepositoryFacets = %q, want %q", overview.RepositoryFacets, tc.wantRepositoryFacets)
			}

			if !slices.Equal(overview.ClassifierFacets, tc.wantClassifierFacets) {
				t.Errorf("ClassifierFacets = %q, want %q", overview.ClassifierFacets, tc.wantClassifierFacets)
			}

			page, err := store.ClassifierPage(t.Context(), query)
			if err != nil {
				t.Fatalf("ClassifierPage() failed: %v", err)
			}

			ids := make([]string, len(page.Items))
			for i, item := range page.Items {
				ids[i] = item.EvaluationID
			}

			if !slices.Equal(ids, tc.wantIDs) {
				t.Errorf("EvaluationIDs = %q, want %q", ids, tc.wantIDs)
			}
		})
	}
}
