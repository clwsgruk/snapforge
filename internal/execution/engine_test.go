package execution

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var errTestFailure = errors.New("test failure")

type echoStepResult struct {
	Value string `json:"value"`
}

func echoWorkflow(ctx dbos.Context, input string) (string, error) {
	result, err := dbos.RunAsStep(ctx, func(context.Context) (echoStepResult, error) {
		return echoStepResult{Value: input}, nil
	}, dbos.WithStepName("echo-input"))

	return result.Value, err
}

func waitingWorkflow(ctx dbos.Context, _ string) (string, error) {
	_, err := dbos.Recv[string](ctx, "never", time.Hour)

	return "", err
}

func failingWorkflow(_ dbos.Context, _ string) (string, error) {
	return "", errTestFailure
}

func TestEngineContextSurvivesParentCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())

	engine, err := New(parent, Config{DatabasePath: filepath.Join(t.TempDir(), "maintenance.db"), ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	cancel()

	select {
	case <-engine.Context().Done():
		t.Fatal("engine context was cancelled with process signal context")
	default:
	}
}

func TestSQLiteWorkflowProjectionAndCancellation(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	engine, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), echoWorkflow, dbos.WithWorkflowName("test.echo"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	t.Cleanup(func() {
		shutdownErr := engine.Shutdown(5 * time.Second)
		if shutdownErr != nil {
			t.Errorf("Shutdown() failed: %v", shutdownErr)
		}
	})

	attributes, err := Attributes("snapcrafters/example", "repository-scan", "")
	if err != nil {
		t.Fatalf("Attributes() failed: %v", err)
	}

	handle, err := dbos.RunWorkflow(engine.Context(), echoWorkflow, "done", dbos.WithWorkflowID("test-scan-1"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("RunWorkflow() failed: %v", err)
	}

	result, err := handle.GetResult()
	if err != nil || result != "done" {
		t.Fatalf("GetResult() = %q, %v, want done", result, err)
	}

	items, err := engine.List(10)
	if err != nil {
		t.Fatalf("List() failed: %v", err)
	}

	if len(items) != 1 || items[0].Repository != "snapcrafters/example" || items[0].Status != "succeeded" {
		t.Fatalf("List() = %#v, want one successful repository execution", items)
	}

	detail, err := engine.Detail("test-scan-1")
	if err != nil {
		t.Fatalf("Detail() failed: %v", err)
	}

	if detail.ID != "test-scan-1" || detail.WorkflowName != "test.echo" || detail.Steps == nil {
		t.Fatalf("Detail() = %#v, want projected workflow and steps", detail)
	}

	if len(detail.Steps) != 1 || string(detail.Steps[0].Output) != `{"value":"done"}` {
		t.Fatalf("Detail().Steps = %#v, want structured step output", detail.Steps)
	}

	if detail.Queue != "" {
		t.Fatalf("Detail().Queue = %q, want internal DBOS queue hidden", detail.Queue)
	}
}

func TestStructuredOutputExcludesScalarValues(t *testing.T) {
	if output := structuredOutput("plain text"); output != nil {
		t.Fatalf("structuredOutput(plain text) = %s, want nil", output)
	}

	if output := structuredOutput(map[string]string{"status": "passed"}); string(output) != `{"status":"passed"}` {
		t.Fatalf("structuredOutput(map) = %s, want JSON object", output)
	}
}

func TestWorkflowOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		kind            string
		status          dbos.WorkflowStatus
		wantOutcome     string
		wantDisposition string
	}{
		{
			name: "writes comment",
			kind: "github-fyi",
			status: dbos.WorkflowStatus{
				ID: "notify:finding-1:writes", Status: dbos.WorkflowStatusSuccess, Output: "true",
			},
			wantOutcome: "comment-sent",
		},
		{
			name: "participation makes comment unnecessary",
			kind: "github-fyi",
			status: dbos.WorkflowStatus{
				ID: "notify:finding-1:writes", Status: dbos.WorkflowStatusSuccess, Output: false,
			},
			wantOutcome: "not-needed",
		},
		{
			name: "writes disabled",
			kind: "github-fyi",
			status: dbos.WorkflowStatus{
				ID: "notify:finding-1:observe:20260904T140000.000000000Z", Status: dbos.WorkflowStatusSuccess,
			},
			wantOutcome: "disabled",
		},
		{
			name: "finding result",
			kind: "finding",
			status: dbos.WorkflowStatus{
				Status: dbos.WorkflowStatusSuccess,
				Output: `{"finding_id":"finding-1","disposition":"non-transient","outcome":"remediation-disabled"}`,
			},
			wantOutcome:     "remediation-disabled",
			wantDisposition: "non-transient",
		},
		{
			name: "failed notification",
			kind: "github-fyi",
			status: dbos.WorkflowStatus{
				ID: "notify:finding-1:writes", Status: dbos.WorkflowStatusError,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			outcome, disposition := workflowOutcome(test.status, test.kind)
			if outcome != test.wantOutcome || disposition != test.wantDisposition {
				t.Fatalf("workflowOutcome() = (%q, %q), want (%q, %q)", outcome, disposition, test.wantOutcome, test.wantDisposition)
			}
		})
	}
}

func TestOperatorVisibleStepExcludesDBOSCoordination(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"DBOS.recv", "DBOS.sleep", "DBOS.getResult"} {
		if operatorVisibleStep(name) {
			t.Errorf("operatorVisibleStep(%q) = true, want DBOS coordination hidden", name)
		}
	}

	for _, name := range []string{"classify-finding", "maintenance.rerun"} {
		if !operatorVisibleStep(name) {
			t.Errorf("operatorVisibleStep(%q) = false, want application step visible", name)
		}
	}
}

func TestListPagePaginatesParentRunsInRepository(t *testing.T) {
	engine, err := New(t.Context(), Config{
		DatabasePath: filepath.Join(t.TempDir(), "monitor.db"), ApplicationVersion: "test-page",
	})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), echoWorkflow, dbos.WithWorkflowName("test.page-echo"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	t.Cleanup(func() { _ = engine.Shutdown(5 * time.Second) }) // Each test uses an isolated temporary DBOS runtime.

	attributes, err := Attributes("snapcrafters/example", "repository-scan", "")
	if err != nil {
		t.Fatalf("Attributes() failed: %v", err)
	}

	for _, id := range []string{"page-run-1", "page-run-2", "page-run-3"} {
		handle, runErr := dbos.RunWorkflow(engine.Context(), echoWorkflow, id,
			dbos.WithWorkflowID(id), dbos.WithWorkflowAttributes(attributes))
		if runErr != nil {
			t.Fatalf("RunWorkflow(%s) failed: %v", id, runErr)
		}

		_, getResultResultErr := handle.GetResult()
		if getResultResultErr != nil {
			t.Fatalf("GetResult(%s) failed: %v", id, getResultResultErr)
		}
	}

	first, err := engine.ListPage(PageQuery{Filter: RunFilterCompleted, Limit: 2})
	if err != nil {
		t.Fatalf("ListPage(first) failed: %v", err)
	}

	if len(first.Runs) != 2 || !first.HasMore || first.Latest == nil {
		t.Fatalf("ListPage(first) = %#v, want two runs, another page, and latest run", first)
	}

	second, err := engine.ListPage(PageQuery{Filter: RunFilterCompleted, Offset: 2, Limit: 2})
	if err != nil {
		t.Fatalf("ListPage(second) failed: %v", err)
	}

	if len(second.Runs) != 1 || second.HasMore {
		t.Fatalf("ListPage(second) = %#v, want final single run", second)
	}
}

func TestAggregateRunStatusIncludesDescendantOutcome(t *testing.T) {
	t.Parallel()

	base := []Projection{{ID: "parent", Status: "succeeded"}}

	cases := []struct {
		name   string
		child  string
		expect string
	}{
		{name: "complete", child: "succeeded", expect: "completed"},
		{name: "failed child", child: "failed", expect: "failed"},
		{name: "active child", child: "running", expect: "in-flight"},
		{name: "cancelled child", child: "cancelled", expect: "cancelled"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			executions := append(append([]Projection{}, base...), Projection{ID: "child", Status: test.child})
			if got := aggregateRunStatus(executions); got != test.expect {
				t.Fatalf("aggregateRunStatus(%s) = %q, want %q", test.child, got, test.expect)
			}
		})
	}
}

func TestCancellationIsProjected(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	engine, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "test-cancel"})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), waitingWorkflow, dbos.WithWorkflowName("test.waiting"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	t.Cleanup(func() { _ = engine.Shutdown(5 * time.Second) }) // Each test uses an isolated temporary DBOS runtime.

	attributes, err := Attributes("snapcrafters/example", "waiting", "finding-1")
	if err != nil {
		t.Fatalf("Attributes() failed: %v", err)
	}

	handle, err := dbos.RunWorkflow(engine.Context(), waitingWorkflow, "", dbos.WithWorkflowID("cancel-me"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("RunWorkflow() failed: %v", err)
	}

	cancelErr := engine.Cancel(handle.GetWorkflowID())
	if cancelErr != nil {
		t.Fatalf("Cancel() failed: %v", cancelErr)
	}

	var items []Projection

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		items, err = engine.List(10)
		if err != nil {
			t.Fatalf("List() failed: %v", err)
		}

		if len(items) == 1 && items[0].Status == "cancelled" {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	if len(items) != 1 || items[0].Status != "cancelled" || items[0].FindingID != "finding-1" {
		t.Fatalf("List() = %#v, want cancelled finding execution", items)
	}

	if t.Context().Err() != nil {
		t.Fatalf("test context unexpectedly cancelled: %v", t.Context().Err())
	}
}

func TestRetryFailedForksImmutableExecution(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	engine, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "test-retry"})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), failingWorkflow, dbos.WithWorkflowName("test.failing"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	t.Cleanup(func() { _ = engine.Shutdown(5 * time.Second) }) // Each test uses an isolated temporary DBOS runtime.

	handle, err := dbos.RunWorkflow(engine.Context(), failingWorkflow, "input", dbos.WithWorkflowID("failed-original"))
	if err != nil {
		t.Fatalf("RunWorkflow() failed: %v", err)
	}

	_, getResultErr := handle.GetResult()
	if getResultErr == nil {
		t.Fatal("GetResult() error = nil, want workflow failure")
	}

	retryID, err := RetryFailed(t.Context(), databasePath, "failed-original")
	if err != nil {
		t.Fatalf("RetryFailed() failed: %v", err)
	}

	if retryID == "" || retryID == "failed-original" {
		t.Fatalf("RetryFailed() ID = %q, want a new execution ID", retryID)
	}

	retry, err := dbos.RetrieveWorkflow[string](engine.Context(), retryID)
	if err != nil {
		t.Fatalf("RetrieveWorkflow(retry) failed: %v", err)
	}

	_, getResultErr2 := retry.GetResult()
	if getResultErr2 == nil {
		t.Fatal("retry GetResult() error = nil, want repeated workflow failure")
	}

	originalStatus, err := handle.GetStatus()
	if err != nil || originalStatus.Status != dbos.WorkflowStatusError {
		t.Fatalf("original GetStatus() = %#v, %v, want immutable ERROR", originalStatus, err)
	}
}

func TestAttributesRequireOneRepository(t *testing.T) {
	t.Parallel()

	_, attributesErr := Attributes("", "repository-scan", "")
	if attributesErr == nil {
		t.Fatal("Attributes() error = nil, want repository invariant")
	}
}

func TestNewRequiresDatabasePath(t *testing.T) {
	t.Parallel()

	_, newErr := New(t.Context(), Config{})
	if newErr == nil {
		t.Fatal("New() error = nil, want database path validation")
	}
}
