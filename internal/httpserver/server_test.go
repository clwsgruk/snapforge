package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
)

var errExecutionNotFound = errors.New("execution not found")

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

type fakeControl struct {
	discoveries   int
	scans         int
	cancellations int
	reruns        int
	retries       int
	retryGuidance string
	detail        execution.Detail
	details       map[string]execution.Detail
	page          execution.Page
	queries       []execution.PageQuery
}

func (c *fakeControl) ExecutionPage(query execution.PageQuery) (execution.Page, error) {
	c.queries = append(c.queries, query)

	return c.page, nil
}

func (c *fakeControl) Discover(string) (string, error) {
	c.discoveries++

	return "discovery-1", nil
}

func (c *fakeControl) Scan(_, _ string) (string, error) {
	c.scans++

	return "scan-1", nil
}

func (c *fakeControl) Cancel(string, string) error {
	c.cancellations++

	return nil
}

func (c *fakeControl) ManualRerun(string, string, string) (string, error) {
	c.reruns++

	return "rerun-override-1", nil
}

func (c *fakeControl) RetryRemediation(_, guidance, _ string) (string, error) {
	c.retries++
	c.retryGuidance = guidance

	return "remediate-retry-1", nil
}
func (*fakeControl) DeliverDecisions(context.Context) error { return nil }
func (c *fakeControl) Execution(id string) (execution.Detail, error) {
	if c.details != nil {
		detail, ok := c.details[id]
		if !ok {
			return execution.Detail{}, errExecutionNotFound
		}

		return detail, nil
	}

	return c.detail, nil
}

type fakeDecisions struct{ decisions []harness.Decision }

func (s *fakeDecisions) DecideActionItem(_ context.Context, decision harness.Decision) (harness.ActionItem, error) {
	s.decisions = append(s.decisions, decision)

	return harness.ActionItem{ID: decision.ActionID, State: decision.State}, nil
}

type statusProvider struct{ status execution.RuntimeStatus }

func (p statusProvider) RuntimeStatus() execution.RuntimeStatus { return p.status }

func (r repository) LatestSnapshot(context.Context) (snapshot.Snapshot, error) {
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
	handler := newControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot}), Monitor: statusProvider{status: execution.RuntimeStatus{LastFinished: "2026-09-02T00:01:00Z"}}, Logger: slog.New(slog.DiscardHandler)}, assets)
	api := httptest.NewRecorder()
	handler.ServeHTTP(api, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/dashboard", nil))

	if api.Code != stdhttp.StatusOK {
		t.Fatalf("status=%d body=%s", api.Code, api.Body.String())
	}

	var body struct {
		dashboard.View
		ApplicationVersion string                  `json:"application_version"`
		Monitor            execution.RuntimeStatus `json:"monitor"`
	}
	if err := json.Unmarshal(api.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}

	if body.Summary.RepositoryCount != 1 {
		t.Errorf("repository count = %d, want 1", body.Summary.RepositoryCount)
	}

	if body.ApplicationVersion != "development" {
		t.Errorf("application version = %q, want development", body.ApplicationVersion)
	}

	if body.Monitor.LastFinished != "2026-09-02T00:01:00Z" {
		t.Errorf("last finished = %q", body.Monitor.LastFinished)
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
	handler := MustNewControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{err: dashboard.ErrNoSnapshot}), Logger: slog.New(slog.DiscardHandler)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/health", nil))

	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), `"status":"starting"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestFailedCycleMakesHealthUnhealthy(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	status := execution.RuntimeStatus{LastFinished: "2026-09-02T01:00:00Z", LastError: "collect: authentication failed"}
	handler := MustNewControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot}), Monitor: statusProvider{status: status}, Logger: slog.New(slog.DiscardHandler)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/health", nil))

	if response.Code != stdhttp.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"status":"unhealthy"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestUnknownAPIRouteReturnsJSONNotFrontend(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	handler := MustNewControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot}), Logger: slog.New(slog.DiscardHandler)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/missing", nil))

	if response.Code != stdhttp.StatusNotFound || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status=%d content-type=%q body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
}

func TestActionEventPageParsesFiltersAndReturnsNewStream(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() })

	_, appendActionEventErr := store.AppendActionEvent(t.Context(), state.ActionEvent{
		EventKey: "push:1", OccurredAt: "2026-09-04T12:00:00Z", Action: "pushed-branch",
		ActorType: state.ActionActorSnapforge, ActorIdentity: "Snapforge", ExecutionID: "remediate:1",
		Repository: "snapcrafters/example", Branch: "maintenance/example",
	})
	if appendActionEventErr != nil {
		t.Fatalf("AppendActionEvent() failed: %v", appendActionEventErr)
	}

	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot.EmptySnapshot()}), ActionEvents: store,
		Logger: slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet,
		"/api/v1/action-events?repository=snapcrafters%2Fexample&actor=Snapforge&from=2026-09-04T00%3A00%3A00Z", nil))

	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), `"action":"pushed-branch"`) ||
		!strings.Contains(response.Body.String(), `"repositories":["snapcrafters/example"]`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}

	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/action-events?page=zero", nil))

	if invalid.Code != stdhttp.StatusBadRequest {
		t.Fatalf("invalid page status=%d body=%s", invalid.Code, invalid.Body.String())
	}
}

func TestMetricsEndpointIncludesApplicationMetrics(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	metrics := telemetry.New()
	handler := MustNewControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot}), Logger: slog.New(slog.DiscardHandler)}, metrics)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/metrics", nil))

	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), "snapforge_http_requests_in_flight") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRequestLogCapturesResponseStatusAndBytes(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"

	var output bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&output, nil))
	handler := MustNewControlHandler(ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot}), Logger: logger})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/missing", nil))

	logLine := output.String()
	if !strings.Contains(logLine, "status=404") || !strings.Contains(logLine, "bytes=") || !strings.Contains(logLine, `route="GET /api/v1/"`) {
		t.Fatalf("log=%s", logLine)
	}
}

func TestDashboardMutationsRequireTrustedIdentityAndCSRF(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	control, decisions := &fakeControl{}, &fakeDecisions{}
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot}), Control: control, Decisions: decisions,
		Approval: ApprovalConfig{Approver: "jon@example.com", IdentityHeader: "Tailscale-User-Login", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		Logger:   slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	dashboardResponse := httptest.NewRecorder()
	handler.ServeHTTP(dashboardResponse, httptest.NewRequest(stdhttp.MethodGet, "https://monitor.example/api/v1/dashboard", nil))

	var dashboardBody struct {
		CSRFToken string `json:"csrf_token"`
	}

	unmarshalErr := json.Unmarshal(dashboardResponse.Body.Bytes(), &dashboardBody)
	if unmarshalErr != nil {
		t.Fatalf("decode dashboard token: %v", unmarshalErr)
	}

	cookies := dashboardResponse.Result().Cookies()
	if dashboardBody.CSRFToken == "" || len(cookies) != 1 {
		t.Fatalf("csrf token=%q cookies=%d", dashboardBody.CSRFToken, len(cookies))
	}

	request := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/repositories/snapcrafters/example/scans", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Origin", "https://monitor.example")
	request.Header.Set("Tailscale-User-Login", "intruder@example.com")
	request.Header.Set("X-Csrf-Token", dashboardBody.CSRFToken)
	request.AddCookie(cookies[0])

	forbidden := httptest.NewRecorder()
	handler.ServeHTTP(forbidden, request)

	if forbidden.Code != stdhttp.StatusForbidden || control.scans != 0 {
		t.Fatalf("untrusted identity status=%d scans=%d", forbidden.Code, control.scans)
	}

	startRequest := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/runs", nil)
	startRequest.RemoteAddr = "127.0.0.1:1234"
	startRequest.Header.Set("Origin", "https://monitor.example")
	startRequest.Header.Set("Tailscale-User-Login", "jon@example.com")
	startRequest.Header.Set("X-Csrf-Token", dashboardBody.CSRFToken)
	startRequest.AddCookie(cookies[0])

	startResponse := httptest.NewRecorder()
	handler.ServeHTTP(startResponse, startRequest)

	if startResponse.Code != stdhttp.StatusAccepted || control.discoveries != 1 {
		t.Fatalf("start run status=%d discoveries=%d body=%s", startResponse.Code, control.discoveries, startResponse.Body.String())
	}

	var started struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal(startResponse.Body.Bytes(), &started); err != nil {
		t.Fatalf("decode discovery: %v", err)
	}

	if started.ExecutionID != "discovery-1" {
		t.Errorf("discovery ID = %q, want discovery-1", started.ExecutionID)
	}

	request = httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/repositories/snapcrafters/example/scans", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Origin", "https://monitor.example")
	request.Header.Set("Tailscale-User-Login", "jon@example.com")
	request.Header.Set("X-Csrf-Token", dashboardBody.CSRFToken)
	request.AddCookie(cookies[0])

	accepted := httptest.NewRecorder()
	handler.ServeHTTP(accepted, request)

	if accepted.Code != stdhttp.StatusAccepted || control.scans != 1 {
		t.Fatalf("approved identity status=%d scans=%d body=%s", accepted.Code, control.scans, accepted.Body.String())
	}

	var scanned struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal(accepted.Body.Bytes(), &scanned); err != nil {
		t.Fatalf("decode scan: %v", err)
	}

	if scanned.ExecutionID != "scan-1" {
		t.Errorf("scan ID = %q, want scan-1", scanned.ExecutionID)
	}

	runRequest := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/executions/rerun-1/rerun", nil)
	runRequest.RemoteAddr = "127.0.0.1:1234"
	runRequest.Header.Set("Origin", "https://monitor.example")
	runRequest.Header.Set("Tailscale-User-Login", "jon@example.com")
	runRequest.Header.Set("X-Csrf-Token", dashboardBody.CSRFToken)
	runRequest.AddCookie(cookies[0])

	runResponse := httptest.NewRecorder()
	handler.ServeHTTP(runResponse, runRequest)

	if runResponse.Code != stdhttp.StatusAccepted || control.reruns != 1 {
		t.Fatalf("rerun status=%d reruns=%d body=%s", runResponse.Code, control.reruns, runResponse.Body.String())
	}

	var rerun struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal(runResponse.Body.Bytes(), &rerun); err != nil {
		t.Fatalf("decode rerun: %v", err)
	}

	if rerun.ExecutionID != "rerun-override-1" {
		t.Errorf("rerun ID = %q, want rerun-override-1", rerun.ExecutionID)
	}

	retryRequest := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/executions/remediate-1/retry-remediation", strings.NewReader(`{"guidance":"Check part ordering"}`))
	retryRequest.RemoteAddr = "127.0.0.1:1234"
	retryRequest.Header.Set("Origin", "https://monitor.example")
	retryRequest.Header.Set("Tailscale-User-Login", "jon@example.com")
	retryRequest.Header.Set("X-Csrf-Token", dashboardBody.CSRFToken)
	retryRequest.AddCookie(cookies[0])

	retryResponse := httptest.NewRecorder()
	handler.ServeHTTP(retryResponse, retryRequest)

	if retryResponse.Code != stdhttp.StatusAccepted || control.retries != 1 || control.retryGuidance != "Check part ordering" || !strings.Contains(retryResponse.Body.String(), "remediate-retry-1") {
		t.Fatalf("remediation retry status=%d retries=%d guidance=%q body=%s", retryResponse.Code, control.retries, control.retryGuidance, retryResponse.Body.String())
	}
}
