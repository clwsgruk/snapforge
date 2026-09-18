package execution

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func oldLayoutWorkflow(ctx dbos.Context, _ string) (string, error) {
	_, runAsStepErr := dbos.RunAsStep(ctx, func(context.Context) (string, error) {
		return "old flat result", nil
	}, dbos.WithStepName("echo-input"))
	if runAsStepErr != nil {
		return "", runAsStepErr
	}

	setEventErr := dbos.SetEvent(ctx, "ready", true)
	if setEventErr != nil {
		return "", setEventErr
	}

	return dbos.Recv[string](ctx, "decision", time.Hour)
}

func TestApplicationVersionIsolatesIncompatibleJournals(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")

	old, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "old-layout", ExecutorID: "upgrade-test"})
	if err != nil {
		t.Fatalf("create old engine: %v", err)
	}

	oldStopped := false

	t.Cleanup(func() {
		if !oldStopped {
			shutdownErr := old.Shutdown(5 * time.Second)
			if shutdownErr != nil {
				t.Errorf("clean up old engine: %v", shutdownErr)
			}
		}
	})

	dbos.RegisterWorkflow(old.Context(), oldLayoutWorkflow, dbos.WithWorkflowName("test.upgrade"))

	launchErr := old.Launch()
	if launchErr != nil {
		t.Fatalf("launch old engine: %v", launchErr)
	}

	_, runWorkflowErr := dbos.RunWorkflow(old.Context(), oldLayoutWorkflow, "", dbos.WithWorkflowID("old-pending"))
	if runWorkflowErr != nil {
		t.Fatalf("start old workflow: %v", runWorkflowErr)
	}

	operationReady, operationErr := dbos.GetEvent[bool](old.Context(), "old-pending", "ready", 5*time.Second)
	if operationErr != nil || !operationReady {
		t.Fatalf("wait for old persisted step: ready=%v err=%v", operationReady, operationErr)
	}

	shutdownErr2 := old.Shutdown(5 * time.Second)
	if shutdownErr2 != nil {
		t.Fatalf("stop old engine: %v", shutdownErr2)
	}

	oldStopped = true

	current, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "new-layout", ExecutorID: "upgrade-test"})
	if err != nil {
		t.Fatalf("create current engine: %v", err)
	}

	t.Cleanup(func() {
		shutdownErr3 := current.Shutdown(time.Second)
		if shutdownErr3 != nil {
			t.Errorf("stop current engine: %v", shutdownErr3)
		}
	})

	// The same step name now has a structured output, incompatible with the old journal.
	dbos.RegisterWorkflow(current.Context(), echoWorkflow, dbos.WithWorkflowName("test.upgrade"))

	launchErr2 := current.Launch()
	if launchErr2 != nil {
		t.Fatalf("launch current engine: %v", launchErr2)
	}

	handle, err := dbos.RunWorkflow(current.Context(), echoWorkflow, "current", dbos.WithWorkflowID("new-execution"))
	if err != nil {
		t.Fatalf("start current workflow: %v", err)
	}

	getResultResult, getResultErr := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
	if getResultErr != nil || getResultResult != "current" {
		t.Fatalf("current workflow result=%q err=%v", getResultResult, getResultErr)
	}

	detail, err := current.Detail("old-pending")
	if err != nil {
		t.Fatalf("read preserved old workflow: %v", err)
	}

	if detail.ApplicationVersion != "old-layout" || detail.Status != "running" || detail.Attempts != 1 || !detail.CompletedAt.IsZero() || detail.Error != "" {
		t.Fatalf("old journal was changed by current runtime: %+v", detail)
	}

	if len(detail.Steps) != 1 || detail.Steps[0].Name != "echo-input" {
		t.Fatalf("old workflow steps=%+v, want unchanged old step", detail.Steps)
	}
}
