package httpserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	stdhttp "net/http"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"

	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/state"
)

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
		Logger: slog.New(slog.DiscardHandler),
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
		Logger: slog.New(slog.DiscardHandler),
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
		`{"status":"completed","summary":"Updated the stale desktop template path.","pr_title":"fix(desktop): update template path","commits":[{"subject":"fix(desktop): update template path","body":"Use the current template.","paths":["snap/snapcraft.yaml"]}],"disposition":"change-proposed"}`+"\n")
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
		Logger: slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, httptest.NewRequest(stdhttp.MethodGet, "/api/v1/executions/agent:child-1", nil))

	if detailResponse.Code != stdhttp.StatusOK {
		t.Fatalf("execution detail status=%d body=%s", detailResponse.Code, detailResponse.Body.String())
	}

	var body executionDetailResponse

	unmarshalErr := json.Unmarshal(detailResponse.Body.Bytes(), &body)
	if unmarshalErr != nil {
		t.Fatalf("decode execution detail: %v", unmarshalErr)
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

	unmarshalErr2 := json.Unmarshal(rootResponse.Body.Bytes(), &rootBody)
	if unmarshalErr2 != nil {
		t.Fatalf("decode root execution detail: %v", unmarshalErr2)
	}

	if len(rootBody.RelatedArtifacts) != 3 || rootBody.RelatedArtifacts[0].Repository != "snapcrafters/example" {
		t.Fatalf("related execution artifacts=%+v, want three artifacts attributed to snapcrafters/example", rootBody.RelatedArtifacts)
	}

	if rootBody.RelatedArtifacts[1].Summary != "Updated the stale desktop template path." {
		t.Fatalf("agent summary=%q, want extracted final summary", rootBody.RelatedArtifacts[1].Summary)
	}

	if rootBody.RelatedArtifacts[1].PRTitle != "fix(desktop): update template path" ||
		len(rootBody.RelatedArtifacts[1].Commits) != 1 || rootBody.RelatedArtifacts[1].Commits[0].Paths[0] != "snap/snapcraft.yaml" {
		t.Fatalf("agent proposal=%+v, want structured PR and commit details", rootBody.RelatedArtifacts[1])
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
