package execution

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestRetryFailedForksImmutableExecution(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	engine := newExecutionTestEngine(t, Config{DatabasePath: databasePath, ApplicationVersion: "test-retry"})

	dbos.RegisterWorkflow(engine.Context(), failingWorkflow, dbos.WithWorkflowName("test.failing"))

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("Launch() failed: %v", launchErr)
	}

	handle, err := dbos.RunWorkflow(engine.Context(), failingWorkflow, retryInput{Value: "immutable input"}, dbos.WithWorkflowID("failed-original"), dbos.WithWorkflowAttributes(map[string]any{RepositoryAttribute: "example/repo", KindAttribute: "repair", FindingAttribute: "finding"}))
	if err != nil {
		t.Fatalf("RunWorkflow() failed: %v", err)
	}

	_, getResultErr := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
	if !errors.Is(getResultErr, errTestFailure) {
		t.Fatalf("GetResult() error = %v, want %v", getResultErr, errTestFailure)
	}

	originalBefore, err := engine.Detail("failed-original")
	if err != nil {
		t.Fatalf("read original journal: %v", err)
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

	_, getResultErr2 := retry.GetResult(dbos.WithHandleTimeout(10 * time.Second))
	// Retrieved SDK errors reconstruct the persisted message, without Go sentinel identity.
	if getResultErr2 == nil || getResultErr2.Error() != errTestFailure.Error() {
		t.Fatalf("retry GetResult() error = %v, want persisted %q", getResultErr2, errTestFailure.Error())
	}

	originalStatus, err := handle.GetStatus()
	if err != nil || originalStatus.Status != dbos.WorkflowStatusError {
		t.Fatalf("original GetStatus() = %#v, %v, want immutable ERROR", originalStatus, err)
	}

	originalAfter, err := engine.Detail("failed-original")
	if err != nil {
		t.Fatalf("read original after retry: %v", err)
	}

	if originalAfter.Projection != originalBefore.Projection ||
		originalAfter.WorkflowName != originalBefore.WorkflowName ||
		originalAfter.ExecutorID != originalBefore.ExecutorID ||
		originalAfter.ApplicationVersion != originalBefore.ApplicationVersion {
		t.Errorf("original projection/runtime changed: before %+v, after %+v", originalBefore, originalAfter)
	}

	if originalAfter.GitHubRun != nil {
		t.Errorf("original gained GitHub run metadata: %+v", originalAfter.GitHubRun)
	}

	if !slices.EqualFunc(originalAfter.Steps, originalBefore.Steps, func(a, b StepProjection) bool {
		return a.ID == b.ID && a.Name == b.Name &&
			a.ChildExecutionID == b.ChildExecutionID &&
			a.StartedAt.Equal(b.StartedAt) && a.CompletedAt.Equal(b.CompletedAt) &&
			a.Error == b.Error && bytes.Equal(a.Output, b.Output)
	}) {
		t.Errorf("original journal changed: before %+v, after %+v", originalBefore, originalAfter)
	}

	retried, err := engine.Detail(retryID)
	if err != nil {
		t.Fatalf("read retry detail: %v", err)
	}

	if retried.ApplicationVersion != "test-retry" || retried.WorkflowName != "test.failing" || retried.Repository != "example/repo" || retried.Kind != "repair" || retried.FindingID != "finding" {
		t.Errorf("retry lost original runtime/metadata: %+v", retried)
	}

	if retried.ExecutorID != originalBefore.ExecutorID {
		t.Errorf("retry executor = %q, want original %q", retried.ExecutorID, originalBefore.ExecutorID)
	}

	var input retryInput
	if err := engine.ReadInput(retryID, &input); err != nil {
		t.Fatalf("read retry input: %v", err)
	}

	if input.Value != "immutable input" {
		t.Errorf("retry input = %+v, want original payload", input)
	}

	if len(originalAfter.Steps) != 1 || len(retried.Steps) != 1 {
		t.Fatalf("original/retry steps = %v / %v, want one journal entry each", originalAfter.Steps, retried.Steps)
	}

	if string(retried.Steps[0].Output) != `{"value":"immutable input"}` {
		t.Errorf("retry step output = %s, want original input", retried.Steps[0].Output)
	}
}
