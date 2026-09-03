package httpserver

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	monitorapp "github.com/clwsgruk/snapcrafters-monitor/internal/features/monitor"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

type statusProvider struct{ status monitorapp.Status }

func (p statusProvider) Status() monitorapp.Status { return p.status }

func (r repository) LatestCycleSnapshot(context.Context) (snapshot.Snapshot, error) {
	return r.snapshot, r.err
}
func TestDashboardAPIAndEmbeddedFrontend(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	snapshot.Repositories = []string{"example"}
	assets := fstest.MapFS{
		"index.html":      {Data: []byte(`<div id="root"></div>`)},
		"assets/app.js":   {Data: []byte(`console.log("test")`)},
		"icons/error.svg": {Data: []byte(`<svg id="error"></svg>`)},
	}
	handler := newHandler(dashboard.NewService(repository{snapshot: snapshot}), statusProvider{status: monitorapp.Status{LastFinished: "2026-09-02T00:01:00Z"}}, slog.New(slog.NewTextHandler(io.Discard, nil)), assets)
	api := httptest.NewRecorder()
	handler.ServeHTTP(api, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/dashboard", nil))
	if api.Code != stdhttp.StatusOK || !strings.Contains(api.Body.String(), `"repository_count":1`) || !strings.Contains(api.Body.String(), `"last_finished":"2026-09-02T00:01:00Z"`) {
		t.Fatalf("status=%d body=%s", api.Code, api.Body.String())
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(stdhttp.MethodGet, "/", nil))
	if page.Code != stdhttp.StatusOK || !strings.Contains(page.Body.String(), `<div id="root"></div>`) {
		t.Fatalf("status=%d body=%s", page.Code, page.Body.String())
	}
	csp := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "font-src 'self' https://assets.ubuntu.com") {
		t.Fatalf("CSP does not allow the Canonical font host: %s", csp)
	}
	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, httptest.NewRequest(stdhttp.MethodGet, "/assets/app.js", nil))
	if asset.Code != stdhttp.StatusOK || !strings.Contains(asset.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("status=%d cache=%s", asset.Code, asset.Header().Get("Cache-Control"))
	}
	icon := httptest.NewRecorder()
	handler.ServeHTTP(icon, httptest.NewRequest(stdhttp.MethodGet, "/icons/error.svg", nil))
	if icon.Code != stdhttp.StatusOK || icon.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(icon.Body.String(), `id="error"`) {
		t.Fatalf("status=%d content-type=%q body=%s", icon.Code, icon.Header().Get("Content-Type"), icon.Body.String())
	}
}
func TestStartingHealth(t *testing.T) {
	handler := MustNewHandler(dashboard.NewService(repository{err: dashboard.ErrNoSnapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/health", nil))
	if response.Code != stdhttp.StatusServiceUnavailable {
		t.Fatalf("status=%d", response.Code)
	}
}

func TestFailedCycleMakesHealthUnhealthy(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	status := monitorapp.Status{LastFinished: "2026-09-02T01:00:00Z", LastError: "collect: authentication failed"}
	handler := MustNewHandler(dashboard.NewService(repository{snapshot: snapshot}), statusProvider{status: status}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/health", nil))
	if response.Code != stdhttp.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"status":"unhealthy"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestUnknownAPIRouteReturnsJSONNotFrontend(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	handler := MustNewHandler(dashboard.NewService(repository{snapshot: snapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/missing", nil))
	if response.Code != stdhttp.StatusNotFound || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status=%d content-type=%q body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
}

func TestMetricsEndpointIncludesApplicationMetrics(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	metrics := telemetry.New()
	handler := MustNewHandler(dashboard.NewService(repository{snapshot: snapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), metrics)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/metrics", nil))
	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), "snapcrafters_monitor_cycles_total") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRequestLogCapturesResponseStatusAndBytes(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	handler := MustNewHandler(dashboard.NewService(repository{snapshot: snapshot}), nil, logger)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/missing", nil))
	logLine := output.String()
	if !strings.Contains(logLine, "status=404") || !strings.Contains(logLine, "bytes=") || !strings.Contains(logLine, `route="GET /api/v1/"`) {
		t.Fatalf("log=%s", logLine)
	}
}
