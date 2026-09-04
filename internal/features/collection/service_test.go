package collection

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

type fakeGateway struct{ include bool }

func (g fakeGateway) Get(_ context.Context, path string, target any) error {
	var payload string
	switch {
	case strings.Contains(path, "tokenator/contents/tokenator.yaml"):
		payload = fmt.Sprintf(`{"content":%q}`, base64.StdEncoding.EncodeToString([]byte("org: snapcrafters\nrepos:\n  - name: example\n")))
	case strings.Contains(path, "example/actions/workflows?"):
		payload = `{"workflows":[{"id":1,"name":"Promote to Stable","path":".github/workflows/promote-to-stable.yml","state":"active"}]}`
	case strings.Contains(path, "/issues?"):
		if g.include {
			payload = `[{"number":7,"title":"Call for testing","html_url":"https://example/issues/7"}]`
		} else {
			payload = `[]`
		}
	case strings.Contains(path, "/pulls?"):
		if g.include {
			payload = `[{"number":4,"title":"Fix CI","html_url":"https://example/pull/4","head":{"ref":"fix-ci"}}]`
		} else {
			payload = `[]`
		}
	case strings.Contains(path, "/actions/runs?") || strings.Contains(path, "/actions/workflows/1/runs?"):
		payload = `{"workflow_runs":[]}`
	case strings.HasSuffix(path, "repos/snapcrafters/example"):
		payload = `{"archived":false,"disabled":false}`
	default:
		return fmt.Errorf("unexpected call: %s", path)
	}
	return json.Unmarshal([]byte(payload), target)
}

func (fakeGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func TestCollectTracksInventoryEpisodes(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	options := Options{StateDir: stateDir, TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml", RunsPerRepository: 50, WorkflowRunsPerWorkflow: 5, FailedLogLines: 80, FailedAnnotationLimit: 20, DryRun: true}
	first := New(fakeGateway{include: true})
	first.now = func() time.Time { return now }
	path, err := first.Collect(t.Context(), options)
	if err != nil {
		t.Fatalf("first Collect() failed: %v", err)
	}
	observation := readTestObject(t, stateDir, path)
	if len(observation["testing_issues"].([]any)) != 1 || len(observation["open_pull_requests"].([]any)) != 1 {
		t.Fatalf("observation=%#v", observation)
	}
	inventory := readLatestTestObject(t, stateDir, "inventory")
	issueKey := "testing-issue:snapcrafters/example:7"
	if inventory["testing_issues"].(map[string]any)[issueKey].(map[string]any)["status"] != "open" {
		t.Fatalf("inventory=%#v", inventory)
	}
	second := New(fakeGateway{})
	second.now = func() time.Time { return now.Add(time.Hour) }
	if _, err := second.Collect(t.Context(), options); err != nil {
		t.Fatalf("second Collect() failed: %v", err)
	}
	inventory = readLatestTestObject(t, stateDir, "inventory")
	if got := inventory["testing_issues"].(map[string]any)[issueKey].(map[string]any)["status"]; got != "resolved_by_absence" {
		t.Fatalf("status=%v", got)
	}
	if err := filepath.WalkDir(stateDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() && strings.HasSuffix(path, ".json") {
			t.Errorf("collector wrote JSON state file %s", path)
		}
		return walkErr
	}); err != nil {
		t.Fatalf("inspect state directory: %v", err)
	}
}

func TestMalformedInventoryStopsCollection(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "inventory.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("write malformed inventory: %v", err)
	}
	service := New(fakeGateway{})
	options := Options{StateDir: stateDir, TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml", DryRun: true}
	if _, err := service.Collect(t.Context(), options); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("expected malformed inventory error, got %v", err)
	}
}

func TestTrimLinesKeepsLateFailures(t *testing.T) {
	lines := []string{}
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("setup %d", i))
	}
	lines = append(lines, "snapcraft internal error: BadRequest()", "Process completed with exit code 1.")
	excerpt := trimLines(strings.Join(lines, "\n"), 8)
	joined := strings.Join(excerpt, "\n")
	if !strings.Contains(joined, "BadRequest") || !strings.Contains(joined, "exit code 1") || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v", excerpt)
	}
}

func TestTrimLinesKeepsUnsupportedDiagnostics(t *testing.T) {
	lines := []string{}
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("build output %d", i))
	}
	diagnostic := "Base 'core20' is not supported by this version of Snapcraft."
	lines = append(lines[:10], append([]string{diagnostic}, lines[10:]...)...)
	excerpt := trimLines(strings.Join(lines, "\n"), 8)
	if joined := strings.Join(excerpt, "\n"); !strings.Contains(joined, diagnostic) || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v, want bounded unsupported-base diagnostic", excerpt)
	}
}

type blockingGateway struct{ started chan struct{} }

func (g blockingGateway) Get(ctx context.Context, _ string, _ any) error {
	close(g.started)
	<-ctx.Done()
	return ctx.Err()
}

func (blockingGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func TestCollectStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	result := make(chan error, 1)
	options := Options{StateDir: t.TempDir(), TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml"}
	go func() {
		_, err := New(blockingGateway{started: started}).Collect(ctx, options)
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("collector did not stop after cancellation")
	}
}

func readTestObject(t *testing.T, stateDir, path string) map[string]any {
	t.Helper()
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	var value map[string]any
	if err := store.ReadDocument(t.Context(), path, &value); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return value
}

func readLatestTestObject(t *testing.T, stateDir, kind string) map[string]any {
	t.Helper()
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	defer func() { _ = store.Close() }() // TempDir cleanup remains authoritative for this test database.
	value := map[string]any{}
	if _, err := store.LatestDocument(t.Context(), kind, &value); err != nil {
		t.Fatalf("read latest %s: %v", kind, err)
	}
	return value
}
