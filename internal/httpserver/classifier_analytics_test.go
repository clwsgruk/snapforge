package httpserver

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/features/analytics"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestClassifierAnalyticsRoutes(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open analytics store: %v", err)
	}
	defer func() { _ = store.Close() }()

	handler := newControlHandler(ControlHandlerOptions{
		Analytics: analytics.New(store),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fstest.MapFS{"index.html": {Data: []byte("analytics shell")}})

	for _, test := range []struct {
		path string
		code int
		body string
	}{
		{path: "/api/v1/analytics/classifiers", code: http.StatusOK, body: `"matches":0`},
		{path: "/api/v1/analytics/matches", code: http.StatusOK, body: `"items":[]`},
		{path: "/api/v1/analytics/matches/999", code: http.StatusNotFound, body: "not found"},
		{path: "/api/v1/analytics/matches/invalid", code: http.StatusBadRequest, body: "positive integer"},
		{path: "/api/v1/analytics/classifiers?limit=1000", code: http.StatusBadRequest, body: "between 1 and 100"},
		{path: "/analytics", code: http.StatusOK, body: "analytics shell"},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))

			if response.Code != test.code || !strings.Contains(response.Body.String(), test.body) {
				t.Fatalf("GET %s returned %d: %s", test.path, response.Code, response.Body.String())
			}
		})
	}
}
