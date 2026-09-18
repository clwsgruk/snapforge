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

type retryInput struct {
	Value string `json:"value"`
}

func failingWorkflow(ctx dbos.Context, input retryInput) (string, error) {
	_, err := dbos.RunAsStep(ctx, func(context.Context) (retryInput, error) {
		return input, nil
	}, dbos.WithStepName("record-original-input"))
	if err != nil {
		return "", err
	}

	return "", errTestFailure
}

func TestEngineContextSurvivesParentCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())

	engine, err := New(parent, Config{DatabasePath: filepath.Join(t.TempDir(), "maintenance.db"), ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() {
		if err := engine.Shutdown(5 * time.Second); err != nil {
			t.Errorf("shutdown unlaunched engine: %v", err)
		}
	})

	cancel()

	select {
	case <-engine.Context().Done():
		t.Fatal("engine context was cancelled with process signal context")
	default:
	}
}

func TestSQLiteWorkflowProjection(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	engine := newExecutionTestEngine(t, Config{DatabasePath: databasePath, ApplicationVersion: "test"})

	dbos.RegisterWorkflow(engine.Context(), echoWorkflow, dbos.WithWorkflowName("test.echo"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	attributes, err := Attributes("snapcrafters/example", "repository-scan", "")
	if err != nil {
		t.Fatalf("Attributes() failed: %v", err)
	}

	handle, err := dbos.RunWorkflow(engine.Context(), echoWorkflow, "done", dbos.WithWorkflowID("test-scan-1"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("RunWorkflow() failed: %v", err)
	}

	result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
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

	engine := newExecutionTestEngine(t, Config{DatabasePath: databasePath, ApplicationVersion: "test-cancel"})

	dbos.RegisterWorkflow(engine.Context(), waitingWorkflow, dbos.WithWorkflowName("test.waiting"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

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

func TestNewRequiresDatabasePath(t *testing.T) {
	t.Parallel()

	_, newErr := New(t.Context(), Config{})
	if newErr == nil {
		t.Fatal("New() error = nil, want database path validation")
	}
}
