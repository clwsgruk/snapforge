package execution

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func oldLayoutWorkflow(ctx dbos.Context, _ string) (string, error) {
	if _, err := dbos.RunAsStep(ctx, func(context.Context) (string, error) {
		return "old flat result", nil
	}, dbos.WithStepName("echo-input")); err != nil {
		return "", err
	}
	if err := dbos.SetEvent(ctx, "ready", true); err != nil {
		return "", err
	}
	return dbos.Recv[string](ctx, "decision", time.Hour)
}

func TestApplicationVersionIsolatesIncompatibleJournals(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "monitor.db")
	old, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "old-layout", ExecutorID: "upgrade-test"})
	if err != nil {
		t.Fatalf("create old engine: %v", err)
	}
	dbos.RegisterWorkflow(old.Context(), oldLayoutWorkflow, dbos.WithWorkflowName("test.upgrade"))
	if err := old.Launch(); err != nil {
		t.Fatalf("launch old engine: %v", err)
	}
	oldStopped := false
	t.Cleanup(func() {
		if !oldStopped {
			if err := old.Shutdown(5 * time.Second); err != nil {
				t.Errorf("clean up old engine: %v", err)
			}
		}
	})
	if _, err := dbos.RunWorkflow(old.Context(), oldLayoutWorkflow, "", dbos.WithWorkflowID("old-pending")); err != nil {
		t.Fatalf("start old workflow: %v", err)
	}
	if ready, err := dbos.GetEvent[bool](old.Context(), "old-pending", "ready", 5*time.Second); err != nil || !ready {
		t.Fatalf("wait for old persisted step: ready=%v err=%v", ready, err)
	}
	if err := old.Shutdown(5 * time.Second); err != nil {
		t.Fatalf("stop old engine: %v", err)
	}
	oldStopped = true

	current, err := New(t.Context(), Config{DatabasePath: databasePath, ApplicationVersion: "new-layout", ExecutorID: "upgrade-test"})
	if err != nil {
		t.Fatalf("create current engine: %v", err)
	}
	// The same step name now has a structured output, incompatible with the old journal.
	dbos.RegisterWorkflow(current.Context(), echoWorkflow, dbos.WithWorkflowName("test.upgrade"))
	if err := current.Launch(); err != nil {
		t.Fatalf("launch current engine: %v", err)
	}
	t.Cleanup(func() {
		if err := current.Shutdown(time.Second); err != nil {
			t.Errorf("stop current engine: %v", err)
		}
	})
	handle, err := dbos.RunWorkflow(current.Context(), echoWorkflow, "current", dbos.WithWorkflowID("new-execution"))
	if err != nil {
		t.Fatalf("start current workflow: %v", err)
	}
	if result, err := handle.GetResult(); err != nil || result != "current" {
		t.Fatalf("current workflow result=%q err=%v", result, err)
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
