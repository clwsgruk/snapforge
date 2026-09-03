package monitor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

type memoryStore struct {
	completion state.CycleCompletion
	failed     bool
}

func (s *memoryStore) BeginCycle(context.Context, string) (int64, error) { return 1, nil }

func (s *memoryStore) CompleteCycle(_ context.Context, completion state.CycleCompletion) (string, error) {
	s.completion = completion
	return "memory://cycle/1", nil
}

func (s *memoryStore) FailCycle(context.Context, int64, error) error {
	s.failed = true
	return nil
}

type gateway struct{}

func (gateway) Get(_ context.Context, path string, target any) error {
	var payload string
	switch {
	case strings.Contains(path, "tokenator/contents/tokenator.yaml"):
		payload = fmt.Sprintf(`{"content":%q}`, base64.StdEncoding.EncodeToString([]byte("repos:\n  - name: example\n")))
	case strings.Contains(path, "example/actions/workflows?"):
		payload = `{"workflows":[{"id":1,"name":"Update","path":".github/workflows/sync-version-with-upstream.yml","state":"active"}]}`
	case strings.Contains(path, "/issues?"):
		payload = `[{"number":7,"title":"Call for testing","html_url":"https://github.com/snapcrafters/example/issues/7"}]`
	case strings.Contains(path, "/pulls?"):
		payload = `[]`
	case strings.Contains(path, "/actions/runs?") || strings.Contains(path, "/actions/workflows/1/runs?"):
		payload = `{"workflow_runs":[]}`
	case strings.HasSuffix(path, "repos/snapcrafters/example"):
		payload = `{"archived":false,"disabled":false}`
	default:
		return fmt.Errorf("not found: %s", path)
	}
	return json.Unmarshal([]byte(payload), target)
}

func (gateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func (gateway) Do(context.Context, string, string, any) error { return nil }

type blockingGateway struct{ started chan struct{} }

func (g blockingGateway) Get(ctx context.Context, _ string, _ any) error {
	close(g.started)
	<-ctx.Done()
	return ctx.Err()
}

func (blockingGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func (blockingGateway) Do(context.Context, string, string, any) error { return nil }

func TestRunOnceBuildsSnapshotWithoutWrites(t *testing.T) {
	stateDir := t.TempDir()
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()
	service := New(Config{StateDir: stateDir, TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml", Agent: "bogus", Model: "test", Interval: time.Hour, ClassifierTimeout: time.Second, RunsPerRepository: 50, WorkflowRunsPerWorkflow: 5, FailedLogLines: 80, FailedAnnotationLimit: 20}, store, gateway{}, discardLogger())
	if err := service.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce() failed: %v", err)
	}
	current, err := store.LatestCycleSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestCycleSnapshot() failed: %v", err)
	}
	if current.CollectedAt == "" || len(current.TestingIssues) != 1 || len(current.Classifications) != 1 || len(current.Actions) != 1 {
		t.Fatalf("snapshot=%#v", current)
	}
	if current.Actions[0].Status != "planned" {
		t.Fatalf("action=%#v", current.Actions[0])
	}
	status := service.Status()
	if status.Running || status.LastCycle == "" || status.LastError != "" {
		t.Fatalf("status=%#v", status)
	}
}

func TestStartWaitsForCancelledCycleToFinish(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	service := New(Config{StateDir: t.TempDir(), TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml", Interval: time.Hour}, &memoryStore{}, blockingGateway{started: started}, discardLogger())
	done := service.Start(ctx)
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scheduler did not finish its cancelled cycle")
	}
}

func TestStatusClearsFailureOnlyAfterSuccessfulCycle(t *testing.T) {
	stateDir := t.TempDir()
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()
	service := New(Config{StateDir: stateDir, TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml", Agent: "bogus", Model: "test", Interval: time.Hour, ClassifierTimeout: time.Second, RunsPerRepository: 50, WorkflowRunsPerWorkflow: 5, FailedLogLines: 80, FailedAnnotationLimit: 20}, store, gateway{}, discardLogger())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := service.RunOnce(ctx); err == nil {
		t.Fatal("expected cancelled cycle")
	}
	if service.Status().LastError == "" {
		t.Fatal("failed cycle must remain visible")
	}
	if err := service.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce() recovery failed: %v", err)
	}
	if service.Status().LastError != "" {
		t.Fatalf("status=%#v", service.Status())
	}
}

func TestAssembleSnapshotRejectsMalformedTypedObservation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "observation.json")
	if err := os.WriteFile(path, []byte(`{"collected_at":"2026-09-02T00:00:00Z","repository_source":"source","repositories":"not-a-list"}`), 0o600); err != nil {
		t.Fatalf("write malformed observation: %v", err)
	}
	if _, err := assembleSnapshot(t.Context(), filepath.Dir(path), path, nil, nil); err == nil {
		t.Fatal("expected typed observation decode failure")
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
