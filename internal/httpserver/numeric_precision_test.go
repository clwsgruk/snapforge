package httpserver

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestDashboardHTTPPreservesExactRunIdentity(t *testing.T) {
	const runID int64 = 9007199254740993

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open numeric dashboard state: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close numeric dashboard state: %v", err)
		}
	})

	if _, err = store.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{
		"collected_at": "2026-09-18T00:00:00Z",
		"repositories": []string{"example"},
	}); err != nil {
		t.Fatalf("persist numeric inventory: %v", err)
	}
	// Raw authoritative bytes avoid a dynamic float projection in the fixture.
	payload := json.RawMessage(fmt.Sprintf(`{"collected_at":"2026-09-18T00:00:00Z","failed_runs":[{"repo":"snapcrafters/example","id":%d,"run_attempt":2,"html_url":"https://github.com/snapcrafters/example/actions/runs/%d"}]}`, runID, runID))

	ref, err := store.CreateDocument(t.Context(), "repository_observation", "numeric", payload)
	if err != nil {
		t.Fatalf("persist numeric observation: %v", err)
	}

	if err = store.CacheDocument(t.Context(), "repository-observation", "example", ref); err != nil {
		t.Fatalf("publish numeric observation cache: %v", err)
	}

	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(store),
		Logger:    slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard", nil).WithContext(t.Context()))

	if response.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d, body = %s", response.Code, response.Body.String())
	}

	var wire struct {
		FailedRuns []struct {
			ID  json.RawMessage `json:"id"`
			URL string          `json:"html_url"`
		} `json:"failed_runs"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
		t.Fatalf("decode dashboard wire fields: %v", err)
	}

	if len(wire.FailedRuns) != 1 {
		t.Fatalf("wire failed runs = %d; want 1", len(wire.FailedRuns))
	}

	run := wire.FailedRuns[0]
	wantToken := strconv.FormatInt(runID, 10)

	wantURL := "https://github.com/snapcrafters/example/actions/runs/" + wantToken + "/attempts/2"
	if string(run.ID) != wantToken || run.URL != wantURL {
		t.Errorf("wire run ID = %s, URL = %q; want %s, %q", run.ID, run.URL, wantToken, wantURL)
	}
}
