package state

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

func analyticsTestStore(t *testing.T) *Store {
	t.Helper()

	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("open analytics test store: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() })

	return store
}

func testEvaluation(id, job string) classifierstats.Evaluation {
	return classifierstats.Evaluation{
		ID: id,
		Attempt: classifierstats.Attempt{
			ID:         "attempt-" + job,
			Repository: "snapcrafters/example",
			RunID:      123,
			RunAttempt: 1,
			JobID:      job,
			JobURL:     "https://github.com/snapcrafters/example/actions/runs/123/job/" + job,
			FailedAt:   "2026-09-01T12:00:00Z",
			TimeSource: "job-completed-at",
		},
		PolicyRevision: "triage-v14",
		Origin:         "live",
		RecordedAt:     "2026-09-01T12:01:00Z",
		Status:         "ok",
		Complete:       true,
		Input:          json.RawMessage(`{"lines":["sample diagnostic"]}`),
		Matches: []classifierstats.Match{{
			Classifier:  "external-transport",
			Family:      "external-service",
			Producer:    "deterministic",
			Disposition: "transient",
			Role:        "representative",
			Confidence:  0.95,
			Evidence:    []string{"sample diagnostic", "sample diagnostic"},
		}},
	}
}

func testClassifierQuery(t *testing.T, store *Store) classifierstats.Query {
	t.Helper()

	watermark, err := store.ClassifierWatermark(t.Context())
	if err != nil {
		t.Fatalf("read analytics watermark: %v", err)
	}

	return classifierstats.Query{
		From:  "2026-09-01T00:00:00Z",
		To:    "2026-10-01T00:00:00Z",
		AsOf:  watermark,
		Limit: 25,
	}
}

func recordEvaluations(t *testing.T, store *Store, evaluations ...classifierstats.Evaluation) {
	t.Helper()

	recordClassifierEvaluationsErr := store.RecordClassifierEvaluations(t.Context(), evaluations)
	if recordClassifierEvaluationsErr != nil {
		t.Fatalf("record classifier evaluations: %v", recordClassifierEvaluationsErr)
	}
}

func TestClassifierCanonicalCountsAndHistory(t *testing.T) {
	store := analyticsTestStore(t)
	first := testEvaluation("first", "1")
	first.Complete = false
	support := first.Matches[0]
	support.Classifier = "github-platform"
	first.Matches = append(first.Matches, support)
	recordEvaluations(t, store, first, first)

	later := testEvaluation("later", "1")
	later.PolicyRevision = "triage-v15"
	later.Matches[0].Classifier = "new-rule"
	replay := testEvaluation("replay", "1")
	replay.Origin = "historical-replay"
	excluded := testEvaluation("excluded", "2")
	excluded.ExcludedReason = "dependent-matrix-cancellation"
	failed := testEvaluation("failed", "3")
	failed.Status = "error"
	unmatched := testEvaluation("unmatched", "4")
	unmatched.Matches = nil
	recordEvaluations(t, store, later, replay, excluded, failed, unmatched)

	query := testClassifierQuery(t, store)

	overview, err := store.ClassifierOverview(t.Context(), query)
	if err != nil {
		t.Fatalf("read overview: %v", err)
	}

	if overview.Matches != 2 || overview.Jobs != 1 || overview.Incomplete != 1 {
		t.Fatalf("counts inflated by retries, replay, errors or exclusions: %+v", overview)
	}

	page, err := store.ClassifierPage(t.Context(), query)
	if err != nil || len(page.Items) != 2 || page.Items[0].ID == 0 {
		t.Fatalf("read match page: %+v, %v", page, err)
	}

	detail, err := store.ClassifierDetail(t.Context(), page.Items[0].ID)
	if err != nil {
		t.Fatalf("read match detail: %v", err)
	}

	if detail.Evaluation.ID != "first" || len(detail.Evaluation.Matches) != 2 || len(detail.History) != 3 {
		t.Fatalf("lost original assessment or sibling/history matches: %+v", detail)
	}

	query.Origin = "historical-replay"

	replayed, err := store.ClassifierOverview(t.Context(), query)
	if err != nil || replayed.Matches != 1 {
		t.Fatalf("explicit replay overview: %+v, %v", replayed, err)
	}
}

func TestClassifierPagesRemainPinnedAcrossInserts(t *testing.T) {
	store := analyticsTestStore(t)

	for index := 1; index <= 3; index++ {
		id := strconv.Itoa(index)
		recordEvaluations(t, store, testEvaluation(id, id))
	}

	query := testClassifierQuery(t, store)
	query.Limit = 2

	first, err := store.ClassifierPage(t.Context(), query)
	if err != nil || len(first.Items) != 2 || first.NextCursor == 0 {
		t.Fatalf("first cursor page: %+v, %v", first, err)
	}

	recordEvaluations(t, store, testEvaluation("new", "new"))

	query.Cursor = first.NextCursor

	second, err := store.ClassifierPage(t.Context(), query)
	if err != nil || len(second.Items) != 1 || second.Items[0].EvaluationID != "1" {
		t.Fatalf("pinned second page: %+v, %v", second, err)
	}

	overview, err := store.ClassifierOverview(t.Context(), query)
	if err != nil || overview.Matches != 3 {
		t.Fatalf("overview did not share page watermark: %+v, %v", overview, err)
	}
}

func TestClassifierProjectionIsAtomicAndRetentionPreservesCounts(t *testing.T) {
	store := analyticsTestStore(t)
	valid := testEvaluation("valid", "1")
	invalid := testEvaluation("invalid", "2")
	invalid.Matches = append(invalid.Matches, invalid.Matches[0])

	recordClassifierEvaluationsErr := store.RecordClassifierEvaluations(t.Context(), []classifierstats.Evaluation{valid, invalid})
	if recordClassifierEvaluationsErr == nil {
		t.Fatal("duplicate match should reject the entire projection")
	}

	watermark, err := store.ClassifierWatermark(t.Context())
	if err != nil || watermark != 0 {
		t.Fatalf("failed transaction left partial evaluations: watermark=%d, error=%v", watermark, err)
	}

	recordEvaluations(t, store, valid)

	count, err := store.ExpireClassifierInputs(t.Context(), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || count != 1 {
		t.Fatalf("expire expanded input: count=%d, error=%v", count, err)
	}

	page, err := store.ClassifierPage(t.Context(), testClassifierQuery(t, store))
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("retention removed match: %+v, %v", page, err)
	}

	detail, err := store.ClassifierDetail(t.Context(), page.Items[0].ID)
	if err != nil || !detail.Evaluation.InputExpired || string(detail.Evaluation.Input) != "null" {
		t.Fatalf("expanded input was not expired: %+v, %v", detail, err)
	}
}

func TestClassifierRetentionExpiresDuplicateDocuments(t *testing.T) {
	store := analyticsTestStore(t)
	payload := map[string]any{
		"jobs": []any{map[string]any{
			"job":     map[string]any{"id": "1", "lines": []string{"private expanded input"}, "annotations": []string{"raw annotation"}},
			"signals": []any{map[string]any{"ClassifierID": "external-transport", "Evidence": []string{"token=secret-value timeout"}}},
		}},
	}

	reference, err := store.CreateDocument(t.Context(), "classification-evidence", "old", payload)
	if err != nil {
		t.Fatalf("create old classification document: %v", err)
	}

	before := time.Now().UTC().Add(time.Hour)

	count, err := store.RedactClassificationDocuments(t.Context(), before)
	if err != nil || count != 1 {
		t.Fatalf("expire duplicate input: count=%d error=%v", count, err)
	}

	var retained json.RawMessage

	readDocumentErr := store.ReadDocument(t.Context(), reference, &retained)
	if readDocumentErr != nil {
		t.Fatalf("read expired assessment: %v", readDocumentErr)
	}

	for _, removed := range []string{"private expanded input", "raw annotation", "secret-value"} {
		if strings.Contains(string(retained), removed) {
			t.Errorf("retention left duplicate input %q", removed)
		}
	}

	for _, preserved := range []string{"external-transport", "timeout", `"analytics_input_expired":true`} {
		if !strings.Contains(string(retained), preserved) {
			t.Errorf("retention removed decision metadata %q", preserved)
		}
	}

	count, err = store.RedactClassificationDocuments(t.Context(), before)
	if err != nil || count != 0 {
		t.Fatalf("retention batch was not resumable: count=%d error=%v", count, err)
	}
}
