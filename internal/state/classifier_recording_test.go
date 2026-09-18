package state

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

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
	store := newTestStore(t)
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

	if overview.Matches != 2 {
		t.Errorf("canonical Matches = %d, want 2", overview.Matches)
	}

	if overview.Jobs != 1 {
		t.Errorf("canonical Jobs = %d, want 1", overview.Jobs)
	}

	if overview.Incomplete != 1 {
		t.Errorf("canonical Incomplete = %d, want 1", overview.Incomplete)
	}

	page, err := store.ClassifierPage(t.Context(), query)
	if err != nil {
		t.Fatalf("ClassifierPage() failed: %v", err)
	}

	if len(page.Items) != 2 {
		t.Fatalf("page item count = %d, want 2", len(page.Items))
	}

	if page.Items[0].ID == 0 {
		t.Fatalf("first match ID = 0, want persisted ID")
	}

	detail, err := store.ClassifierDetail(t.Context(), page.Items[0].ID)
	if err != nil {
		t.Fatalf("read match detail: %v", err)
	}

	if detail.Evaluation.ID != "first" {
		t.Errorf("detail Evaluation.ID = %q, want first", detail.Evaluation.ID)
	}

	if len(detail.Evaluation.Matches) != 2 {
		t.Errorf("detail match count = %d, want 2", len(detail.Evaluation.Matches))
	}

	if len(detail.History) != 3 {
		t.Errorf("detail history count = %d, want 3", len(detail.History))
	}

	query.Origin = "historical-replay"

	replayed, err := store.ClassifierOverview(t.Context(), query)
	if err != nil || replayed.Matches != 1 {
		t.Fatalf("explicit replay overview: %+v, %v", replayed, err)
	}
}

func TestClassifierPagesRemainPinnedAcrossInserts(t *testing.T) {
	store := newTestStore(t)

	for index := 1; index <= 3; index++ {
		id := strconv.Itoa(index)
		recordEvaluations(t, store, testEvaluation(id, id))
	}

	query := testClassifierQuery(t, store)
	query.Limit = 2

	first, err := store.ClassifierPage(t.Context(), query)
	if err != nil {
		t.Fatalf("ClassifierPage(first) failed: %v", err)
	}

	if len(first.Items) != 2 {
		t.Fatalf("first page item count = %d, want 2", len(first.Items))
	}

	firstIDs := []string{first.Items[0].EvaluationID, first.Items[1].EvaluationID}
	if !slices.Equal(firstIDs, []string{"3", "2"}) {
		t.Errorf("first EvaluationIDs = %q, want [3 2]", firstIDs)
	}

	if first.NextCursor != first.Items[1].ID {
		t.Errorf("first NextCursor = %d, want last item ID %d", first.NextCursor, first.Items[1].ID)
	}

	if first.AsOf != query.AsOf {
		t.Errorf("first AsOf = %d, want query watermark %d", first.AsOf, query.AsOf)
	}

	recordEvaluations(t, store, testEvaluation("new", "new"))

	query.Cursor = first.NextCursor

	second, err := store.ClassifierPage(t.Context(), query)
	if err != nil {
		t.Fatalf("ClassifierPage(second) failed: %v", err)
	}

	if len(second.Items) != 1 {
		t.Fatalf("second page item count = %d, want 1", len(second.Items))
	}

	if second.Items[0].EvaluationID != "1" {
		t.Errorf("second EvaluationID = %q, want 1", second.Items[0].EvaluationID)
	}

	if second.NextCursor != 0 {
		t.Errorf("second NextCursor = %d, want 0 at end", second.NextCursor)
	}

	if second.AsOf != first.AsOf {
		t.Errorf("second AsOf = %d, want original %d", second.AsOf, first.AsOf)
	}

	overview, err := store.ClassifierOverview(t.Context(), query)
	if err != nil {
		t.Fatalf("ClassifierOverview() failed: %v", err)
	}

	if overview.Matches != 3 {
		t.Errorf("pinned Matches = %d, want 3", overview.Matches)
	}

	if overview.AsOf != first.AsOf {
		t.Errorf("overview AsOf = %d, want page watermark %d", overview.AsOf, first.AsOf)
	}
}

func TestClassifierProjectionIsAtomicAndRetentionPreservesCounts(t *testing.T) {
	store := newTestStore(t)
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
	store := newTestStore(t)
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
