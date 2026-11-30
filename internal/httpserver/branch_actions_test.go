package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type stubActionDispatcher struct {
	input      branch.DispatchRequest
	calls      int
	submission branch.Submission
	err        error
}

func (d *stubActionDispatcher) Submit(_ context.Context, _ branch.View, input branch.DispatchRequest) (branch.Submission, error) {
	d.calls++
	d.input = input

	return d.submission, d.err
}

func TestBranchHandlerDispatchesSameOriginAction(t *testing.T) {
	dispatcher := &stubActionDispatcher{submission: branch.Submission{
		RequestID: "req-scan", Action: operation.ActionScan, State: "submitted",
		SubmittedAt: time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC),
	}}
	reader := &stubSnapshotReader{view: branch.View{
		Snapshot: snapshot.EmptySnapshot(), Trusted: true, MutationsEnabled: true,
	}}
	handler := newBranchHandler(BranchHandlerOptions{
		Reader: reader, Dispatcher: dispatcher, AllowedHosts: []string{"dashboard.example"},
	}, fstest.MapFS{"index.html": {Data: []byte("embedded dashboard")}})

	dashboardResponse := httptest.NewRecorder()
	handler.ServeHTTP(dashboardResponse, httptest.NewRequest(http.MethodGet, "http://dashboard.example/api/v1/dashboard", nil))

	var dashboard struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(dashboardResponse.Body.Bytes(), &dashboard); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "http://dashboard.example/api/v1/actions",
		strings.NewReader(`{"request_id":"req-scan","action":"scan-now"}`))
	request.Header.Set("Origin", "http://dashboard.example")
	request.Header.Set("X-Csrf-Token", dashboard.CSRFToken)
	request.AddCookie(dashboardResponse.Result().Cookies()[0])

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted || dispatcher.calls != 1 || dispatcher.input.RequestID != "req-scan" {
		t.Fatalf("action status = %d body=%s calls=%d input=%+v", response.Code, response.Body, dispatcher.calls, dispatcher.input)
	}

	if !strings.Contains(response.Body.String(), `"request_id":"req-scan"`) || !strings.Contains(response.Body.String(), `"state":"submitted"`) {
		t.Errorf("action response = %s", response.Body)
	}
}

func TestBranchHandlerRejectsActionBeforeDispatch(t *testing.T) {
	dispatcher := &stubActionDispatcher{}
	handler := newBranchHandler(BranchHandlerOptions{
		Reader: &stubSnapshotReader{view: branch.View{Snapshot: snapshot.EmptySnapshot()}}, Dispatcher: dispatcher,
		AllowedHosts: []string{"dashboard.example"},
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "http://dashboard.example/api/v1/actions",
		strings.NewReader(`{"request_id":"req-forged","action":"approve"}`)))

	if response.Code != http.StatusForbidden || dispatcher.calls != 0 {
		t.Fatalf("forged action status = %d calls = %d", response.Code, dispatcher.calls)
	}
}
