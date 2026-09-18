package httpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestDashboardHTTPPreservesExactRunIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   int64
	}{
		{name: "ordinary", id: 32958248855},
		{name: "above JavaScript safe range", id: 9007199254740993},
		{name: "maximum int64", id: 9223372036854775807},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			payload := json.RawMessage(fmt.Sprintf(`{"collected_at":"2026-09-18T00:00:00Z","failed_runs":[{"repo":"snapcrafters/example","id":%d,"run_attempt":2,"html_url":"https://github.com/snapcrafters/example/actions/runs/%d"}]}`, tc.id, tc.id))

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
			wantToken := strconv.FormatInt(tc.id, 10)

			wantURL := "https://github.com/snapcrafters/example/actions/runs/" + wantToken + "/attempts/2"
			if string(run.ID) != wantToken || run.URL != wantURL {
				t.Errorf("wire run ID = %s, URL = %q; want %s, %q", run.ID, run.URL, wantToken, wantURL)
			}
		})
	}
}

func TestExecutionHTTPPreservesJournalNumericLexemes(t *testing.T) {
	const (
		runID  int64 = 9007199254740993
		url          = "https://github.com/snapcrafters/example/actions/runs/9007199254740993/attempts/2"
		output       = `{"source":{"run_id":9007199254740993,"run_attempt":2},"jobs":[{"job":{"id":"9223372036854775807","lines":null}}],"unknown_max":9223372036854775807,"opaque":1e400,"legacy_decimal":1.0}`
	)

	detail := execution.Detail{
		Projection: execution.Projection{ID: "numeric-finding", Status: "succeeded"},
		GitHubRun: &execution.GitHubRun{
			ID:                runID,
			URL:               url,
			TriggeringAttempt: 2,
			CurrentAttempt:    2,
		},
		Steps: []execution.StepProjection{{
			ID:     1,
			Name:   "classify-finding",
			Output: json.RawMessage(output),
		}},
	}
	handler := newControlHandler(ControlHandlerOptions{
		Control: &fakeControl{detail: detail},
		Logger:  slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	t.Run("execution detail", func(t *testing.T) {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/executions/numeric-finding", nil).WithContext(t.Context()))

		if response.Code != http.StatusOK {
			t.Fatalf("execution detail status = %d, body = %s", response.Code, response.Body.String())
		}

		var wire struct {
			GitHubRun struct {
				ID  json.RawMessage `json:"id"`
				URL string          `json:"url"`
			} `json:"github_run"`
			Steps []struct {
				Output json.RawMessage `json:"output"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
			t.Fatalf("decode execution detail fields: %v", err)
		}

		if string(wire.GitHubRun.ID) != "9007199254740993" || wire.GitHubRun.URL != url {
			t.Errorf("wire GitHub run ID = %s, URL = %q", wire.GitHubRun.ID, wire.GitHubRun.URL)
		}

		if len(wire.Steps) != 1 {
			t.Fatalf("wire steps = %d; want 1", len(wire.Steps))
		}

		if !bytes.Equal(wire.Steps[0].Output, []byte(output)) {
			t.Errorf("journal output changed: %s; want %s", wire.Steps[0].Output, output)
		}
	})

	for _, tc := range []struct {
		name        string
		query       string
		disposition string
	}{
		{name: "inline step output", disposition: `inline; filename="step-1-result.json"`},
		{name: "downloaded step output", query: "?download=1", disposition: `attachment; filename="step-1-result.json"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/executions/numeric-finding/steps/1/output"+tc.query, nil).WithContext(t.Context()))

			if response.Code != http.StatusOK {
				t.Fatalf("step output status = %d, body = %s", response.Code, response.Body.String())
			}

			if got := response.Header().Get("Content-Disposition"); got != tc.disposition {
				t.Errorf("output disposition = %q; want %q", got, tc.disposition)
			}

			var compact bytes.Buffer
			if err := json.Compact(&compact, response.Body.Bytes()); err != nil {
				t.Fatalf("compact served journal output: %v", err)
			}

			if compact.String() != output {
				t.Errorf("numeric/string/optional journal lexemes changed: %s; want %s", compact.String(), output)
			}
		})
	}
}
