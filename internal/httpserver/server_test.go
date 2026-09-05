package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/artifact"
	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

type fakeControl struct {
	discoveries int
	scans       int
	reruns      int
	detail      execution.Detail
	details     map[string]execution.Detail
	page        execution.Page
	queries     []execution.PageQuery
}

func (c *fakeControl) ExecutionPage(query execution.PageQuery) (execution.Page, error) {
	c.queries = append(c.queries, query)
	return c.page, nil
}

func (c *fakeControl) Discover(string) (string, error)  { c.discoveries++; return "discovery-1", nil }
func (c *fakeControl) Scan(_, _ string) (string, error) { c.scans++; return "scan-1", nil }
func (*fakeControl) Cancel(string, string) error        { return nil }
func (c *fakeControl) ManualRerun(string, string, string) (string, error) {
	c.reruns++
	return "rerun-override-1", nil
}
func (*fakeControl) DeliverDecisions(context.Context) error { return nil }
func (c *fakeControl) Execution(id string) (execution.Detail, error) {
	if c.details != nil {
		detail, ok := c.details[id]
		if !ok {
			return execution.Detail{}, errors.New("execution not found")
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
	handler := newHandler(dashboard.New(repository{snapshot: snapshot}), statusProvider{status: execution.RuntimeStatus{LastFinished: "2026-09-02T00:01:00Z"}}, slog.New(slog.NewTextHandler(io.Discard, nil)), assets)
	api := httptest.NewRecorder()
	handler.ServeHTTP(api, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/dashboard", nil))
	if api.Code != stdhttp.StatusOK || !strings.Contains(api.Body.String(), `"repository_count":1`) ||
		!strings.Contains(api.Body.String(), `"application_version":"development"`) ||
		!strings.Contains(api.Body.String(), `"last_finished":"2026-09-02T00:01:00Z"`) {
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

func TestExecutionPageAPIUsesRepositoryPagination(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	root := execution.Projection{ID: "parent-1", Kind: "maintenance.scheduled-discovery", Status: "succeeded"}
	control := &fakeControl{page: execution.Page{
		Latest: &execution.Run{Root: root, Executions: []execution.Projection{root}, Status: "completed"},
		Runs:   []execution.Run{{Root: root, Executions: []execution.Projection{root}, Status: "completed"}},
		Offset: 10, Limit: 10, HasMore: true,
	}}
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot}), Control: control,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet,
		"/api/v1/executions?view=completed&page=2&page_size=10", nil))
	if response.Code != stdhttp.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(control.queries) != 1 || control.queries[0].Filter != execution.RunFilterCompleted ||
		control.queries[0].Offset != 10 || control.queries[0].Limit != 10 {
		t.Fatalf("queries=%#v, want completed second page", control.queries)
	}
	if !strings.Contains(response.Body.String(), `"has_previous":true`) ||
		!strings.Contains(response.Body.String(), `"has_next":true`) ||
		!strings.Contains(response.Body.String(), `"parent-1"`) {
		t.Fatalf("body=%s, want paginated parent run", response.Body.String())
	}
}

func TestStartingHealth(t *testing.T) {
	handler := MustNewHandler(dashboard.New(repository{err: dashboard.ErrNoSnapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	handler := MustNewHandler(dashboard.New(repository{snapshot: snapshot}), statusProvider{status: status}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/health", nil))
	if response.Code != stdhttp.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"status":"unhealthy"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestUnknownAPIRouteReturnsJSONNotFrontend(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	handler := MustNewHandler(dashboard.New(repository{snapshot: snapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	if _, err := store.AppendActionEvent(t.Context(), state.ActionEvent{
		EventKey: "push:1", OccurredAt: "2026-09-04T12:00:00Z", Action: "pushed-branch",
		ActorType: state.ActionActorSnapforge, ActorIdentity: "Snapforge", ExecutionID: "remediate:1",
		Repository: "snapcrafters/example", Branch: "maintenance/example",
	}); err != nil {
		t.Fatalf("AppendActionEvent() failed: %v", err)
	}
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot.EmptySnapshot()}), ActionEvents: store,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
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
	handler := MustNewHandler(dashboard.New(repository{snapshot: snapshot}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), metrics)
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
	handler := MustNewHandler(dashboard.New(repository{snapshot: snapshot}), nil, logger)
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
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	dashboardResponse := httptest.NewRecorder()
	handler.ServeHTTP(dashboardResponse, httptest.NewRequest(stdhttp.MethodGet, "https://monitor.example/api/v1/dashboard", nil))
	var dashboardBody struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(dashboardResponse.Body.Bytes(), &dashboardBody); err != nil {
		t.Fatalf("decode dashboard token: %v", err)
	}
	cookies := dashboardResponse.Result().Cookies()
	if dashboardBody.CSRFToken == "" || len(cookies) != 1 {
		t.Fatalf("csrf token=%q cookies=%d", dashboardBody.CSRFToken, len(cookies))
	}

	request := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/repositories/snapcrafters/example/scans", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Origin", "https://monitor.example")
	request.Header.Set("Tailscale-User-Login", "intruder@example.com")
	request.Header.Set("X-CSRF-Token", dashboardBody.CSRFToken)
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
	startRequest.Header.Set("X-CSRF-Token", dashboardBody.CSRFToken)
	startRequest.AddCookie(cookies[0])
	startResponse := httptest.NewRecorder()
	handler.ServeHTTP(startResponse, startRequest)
	if startResponse.Code != stdhttp.StatusAccepted || control.discoveries != 1 ||
		!strings.Contains(startResponse.Body.String(), "discovery-1") {
		t.Fatalf("start run status=%d discoveries=%d body=%s", startResponse.Code, control.discoveries, startResponse.Body.String())
	}

	request = httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/repositories/snapcrafters/example/scans", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Origin", "https://monitor.example")
	request.Header.Set("Tailscale-User-Login", "jon@example.com")
	request.Header.Set("X-CSRF-Token", dashboardBody.CSRFToken)
	request.AddCookie(cookies[0])
	accepted := httptest.NewRecorder()
	handler.ServeHTTP(accepted, request)
	if accepted.Code != stdhttp.StatusAccepted || control.scans != 1 {
		t.Fatalf("approved identity status=%d scans=%d body=%s", accepted.Code, control.scans, accepted.Body.String())
	}

	runRequest := httptest.NewRequest(stdhttp.MethodPost, "https://monitor.example/api/v1/executions/rerun-1/rerun", nil)
	runRequest.RemoteAddr = "127.0.0.1:1234"
	runRequest.Header.Set("Origin", "https://monitor.example")
	runRequest.Header.Set("Tailscale-User-Login", "jon@example.com")
	runRequest.Header.Set("X-CSRF-Token", dashboardBody.CSRFToken)
	runRequest.AddCookie(cookies[0])
	runResponse := httptest.NewRecorder()
	handler.ServeHTTP(runResponse, runRequest)
	if runResponse.Code != stdhttp.StatusAccepted || control.reruns != 1 || !strings.Contains(runResponse.Body.String(), "rerun-override-1") {
		t.Fatalf("rerun status=%d reruns=%d body=%s", runResponse.Code, control.reruns, runResponse.Body.String())
	}
}

func TestExecutionDetailAPI(t *testing.T) {
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-02T00:00:00Z"
	detail := execution.Detail{
		Projection:   execution.Projection{ID: "workflow-1", Repository: "snapcrafters/example", Status: "running"},
		WorkflowName: "maintenance.repository-scan", Steps: []execution.StepProjection{{
			ID: 1, Name: "collect-repository",
			Output: json.RawMessage(`{"status":"collected"}`),
		}},
	}
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot}), Control: &fakeControl{detail: detail},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/workflow-1", nil))
	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), `"name":"collect-repository"`) ||
		!strings.Contains(response.Body.String(), `"output":{"status":"collected"}`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), `"started_at"`) || strings.Contains(response.Body.String(), `"completed_at"`) {
		t.Fatalf("zero optional timestamp leaked into response body=%s", response.Body.String())
	}
	output := httptest.NewRecorder()
	handler.ServeHTTP(output, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/workflow-1/steps/1/output", nil))
	if output.Code != stdhttp.StatusOK || output.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		output.Header().Get("Content-Disposition") != `inline; filename="step-1-result.json"` ||
		!strings.Contains(output.Body.String(), "  \"status\": \"collected\"") {
		t.Fatalf("step output status=%d headers=%v body=%s", output.Code, output.Header(), output.Body.String())
	}
	download := httptest.NewRecorder()
	handler.ServeHTTP(download, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/workflow-1/steps/1/output?download=1", nil))
	if download.Header().Get("Content-Disposition") != `attachment; filename="step-1-result.json"` {
		t.Fatalf("step download content disposition=%q", download.Header().Get("Content-Disposition"))
	}
}

func TestExecutionArtifactsAreBrowsableAndScopedToTheExecution(t *testing.T) {
	metadata, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	defer func() { _ = metadata.Close() }() // Test assertions report the behavior under test, not temporary database cleanup.
	artifacts, err := artifact.New(filepath.Join(t.TempDir(), "artifacts"), metadata, artifact.DefaultCapacity)
	if err != nil {
		t.Fatalf("artifact.New() failed: %v", err)
	}
	put := func(kind, content string) artifact.Record {
		t.Helper()
		record, putErr := artifacts.Put(t.Context(), artifact.Record{
			ExecutionID: "finding-1", Repository: "snapcrafters/example",
			Kind: kind, CreatedAt: time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC),
		}, strings.NewReader(content), 1<<20)
		if putErr != nil {
			t.Fatalf("artifacts.Put(%q) failed: %v", kind, putErr)
		}
		return record
	}
	patch := put("patch", "diff --git a/snapcraft.yaml b/snapcraft.yaml\n")
	agentLog := put("agent-log", "agent completed remediation\n"+
		`{"status":"completed","summary":"Updated the stale desktop template path.","disposition":"change-proposed"}`+"\n")
	validationLog := put("validation-log", "snap build completed\n")
	validationPayload, err := json.Marshal(map[string]any{"commands": []any{map[string]string{"log_path": validationLog.Reference}}})
	if err != nil {
		t.Fatalf("marshal validation manifest: %v", err)
	}
	validation, err := artifacts.Put(t.Context(), artifact.Record{
		ExecutionID: "finding-1", Repository: "snapcrafters/example",
		Kind: "validation",
	}, bytes.NewReader(validationPayload), 1<<20)
	if err != nil {
		t.Fatalf("put validation manifest: %v", err)
	}
	snap := put("snap-build", "binary snap content")
	unrelated := put("agent-log", "not referenced by this execution\n")
	stalePatch := put("patch", "stale patch from a reused workflow ID\n")
	stepOutput, err := json.Marshal(map[string]any{"patch": patch, "log": agentLog, "validation": validation, "snap": snap})
	if err != nil {
		t.Fatalf("marshal step output: %v", err)
	}
	root := execution.Detail{Projection: execution.Projection{
		ID: "scheduled-1", Kind: "maintenance.scheduled-discovery",
		Status: "succeeded",
	}, Steps: []execution.StepProjection{{
		ID: 1, Name: "scan",
		ChildExecutionID: "parent-1",
	}, {ID: 2, Name: "reused-scan", ChildExecutionID: "stale-child"}}}
	parent := execution.Detail{
		Projection: execution.Projection{
			ID: "parent-1", ParentID: root.ID,
			Repository: "snapcrafters/example", Status: "succeeded",
		},
		Steps: []execution.StepProjection{{ID: 1, Name: "persist-artifacts", Output: stepOutput}},
	}
	child := execution.Detail{Projection: execution.Projection{
		ID: "agent:child-1", ParentID: parent.ID,
		Repository: "snapcrafters/example", Status: "succeeded",
	}}
	staleOutput, err := json.Marshal(map[string]any{"patch": stalePatch})
	if err != nil {
		t.Fatalf("marshal stale step output: %v", err)
	}
	stale := execution.Detail{
		Projection: execution.Projection{
			ID: "stale-child", ParentID: "older-scheduled-run",
			Repository: "snapcrafters/example", Status: "succeeded",
		},
		Steps: []execution.StepProjection{{ID: 1, Name: "persist-artifacts", Output: staleOutput}},
	}
	control := &fakeControl{details: map[string]execution.Detail{
		root.ID: root, parent.ID: parent, child.ID: child, stale.ID: stale,
	}}
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-04T12:00:00Z"
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot}), Control: control, Artifacts: artifacts,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/agent:child-1", nil))
	if detailResponse.Code != stdhttp.StatusOK {
		t.Fatalf("execution detail status=%d body=%s", detailResponse.Code, detailResponse.Body.String())
	}
	var body executionDetailResponse
	if err := json.Unmarshal(detailResponse.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode execution detail: %v", err)
	}
	if len(body.Artifacts) != 3 {
		t.Fatalf("execution artifacts=%+v, want patch, agent log, and validation log", body.Artifacts)
	}
	if strings.Contains(detailResponse.Body.String(), artifactReferencePrefix) || strings.Contains(detailResponse.Body.String(), metadata.Root()) {
		t.Fatalf("execution detail leaked an internal artifact reference or path: %s", detailResponse.Body.String())
	}
	rootResponse := httptest.NewRecorder()
	handler.ServeHTTP(rootResponse, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/"+root.ID, nil))
	var rootBody executionDetailResponse
	if err := json.Unmarshal(rootResponse.Body.Bytes(), &rootBody); err != nil {
		t.Fatalf("decode root execution detail: %v", err)
	}
	if len(rootBody.RelatedArtifacts) != 3 || rootBody.RelatedArtifacts[0].Repository != "snapcrafters/example" {
		t.Fatalf("related execution artifacts=%+v, want three artifacts attributed to snapcrafters/example", rootBody.RelatedArtifacts)
	}
	if rootBody.RelatedArtifacts[1].Summary != "Updated the stale desktop template path." {
		t.Fatalf("agent summary=%q, want extracted final summary", rootBody.RelatedArtifacts[1].Summary)
	}
	if rootBody.RelatedArtifacts[1].Disposition != "change-proposed" {
		t.Fatalf("agent disposition=%q, want change-proposed", rootBody.RelatedArtifacts[1].Disposition)
	}
	rolledUpPatch := httptest.NewRecorder()
	handler.ServeHTTP(rolledUpPatch, httptest.NewRequest(stdhttp.MethodGet, rootBody.RelatedArtifacts[0].URL, nil))
	if rolledUpPatch.Code != stdhttp.StatusOK {
		t.Fatalf("rolled-up patch status=%d body=%q", rolledUpPatch.Code, rolledUpPatch.Body.String())
	}

	patchResponse := httptest.NewRecorder()
	handler.ServeHTTP(patchResponse, httptest.NewRequest(stdhttp.MethodGet, body.Artifacts[0].URL, nil))
	if patchResponse.Code != stdhttp.StatusOK || patchResponse.Body.String() != "diff --git a/snapcraft.yaml b/snapcraft.yaml\n" {
		t.Fatalf("patch status=%d body=%q", patchResponse.Code, patchResponse.Body.String())
	}
	if patchResponse.Header().Get("Content-Type") != "text/plain; charset=utf-8" ||
		!strings.HasPrefix(patchResponse.Header().Get("Content-Disposition"), "inline;") || patchResponse.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("patch headers=%v", patchResponse.Header())
	}

	unrelatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unrelatedResponse, httptest.NewRequest(stdhttp.MethodGet,
		"/api/v1/executions/agent:child-1/artifacts/"+unrelated.SHA256, nil))
	if unrelatedResponse.Code != stdhttp.StatusNotFound {
		t.Fatalf("unreferenced artifact status=%d body=%s", unrelatedResponse.Code, unrelatedResponse.Body.String())
	}
}
