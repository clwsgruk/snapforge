package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestBranchActionHistoryUsesPublishedDecisionsAndReceipts(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 30, 20, 50, 0, 0, time.UTC)
	view := branch.View{
		Audit: []snapshot.AuditEntry{
			{
				EventID: "evt-scan", OperationID: "op-scan", RecordedAt: now.Add(-time.Minute), Action: "scan.succeeded",
				Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, Actor: operation.OperatorActor, RequestID: "req-scan",
			},
			{
				EventID: "evt-apply", OperationID: "op-apply", RecordedAt: now, Action: "apply.succeeded", Repository: "snapcrafters/example",
				Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, Actor: "github-actions[bot]",
			},
			{
				EventID: "evt-decision", OperationID: "op-decision", RecordedAt: now.Add(-2 * time.Minute), Action: "decision.succeeded",
				Status: operation.StatusSucceeded, Outcome: operation.OutcomeRejected, Repository: "snapcrafters/example", Actor: operation.OperatorActor,
			},
			{
				EventID: "evt-skipped", OperationID: "op-skipped", RecordedAt: now, Action: "apply.skipped",
				Status: operation.StatusSkipped, Outcome: operation.OutcomeSkippedNoWriteCredential, Actor: "github-actions[bot]",
			},
		},
		Operations: []branch.Operation{{Operation: snapshot.Operation{
			ID: "op-apply", Receipts: []operation.EffectReceipt{{
				Effect: operation.EffectPullRequest, URL: "https://github.com/snapcrafters/example/pull/12",
			}},
		}}},
	}
	handler := newBranchHandler(BranchHandlerOptions{
		Reader: &stubSnapshotReader{view: view}, AllowedHosts: []string{"dashboard.example"},
	}, fstest.MapFS{})

	read := func(query string) actionEventPage {
		t.Helper()

		request := httptest.NewRequest(http.MethodGet, "http://dashboard.example/api/v1/action-events"+query, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("action events status %d, want 200: %s", response.Code, response.Body)
		}

		var page actionEventPage
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode action events: %v", err)
		}

		return page
	}

	page := read("?page_size=1")
	if len(page.Events) != 1 || !page.HasNext || len(page.Facets.Actions) != 3 {
		t.Fatalf("unexpected first page: %+v", page)
	}

	event := page.Events[0]
	if event.Action != "opened-pull-request" || event.OperationID != "op-apply" ||
		event.ExternalURL != "https://github.com/snapcrafters/example/pull/12" {
		t.Fatalf("receipt did not project to action history: %+v", event)
	}

	page = read("?actor=jnsgruk&action=requested-scan")
	if len(page.Events) != 1 || page.Events[0].OperationID != "op-scan" || page.Events[0].ActorType != "operator" {
		t.Fatalf("operator filter did not select the authenticated scan: %+v", page)
	}

	page = read("?repository=missing")
	if page.Events == nil || len(page.Events) != 0 || page.HasNext {
		t.Fatalf("empty filter result did not preserve an empty events array: %+v", page)
	}
}
