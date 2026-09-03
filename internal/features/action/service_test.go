package action

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls [][]string
	code  int
}

type cancellingRunner struct{ cancel context.CancelFunc }

func (r cancellingRunner) Do(ctx context.Context, _, _ string, _ any) error {
	r.cancel()
	return ctx.Err()
}

func (r *fakeRunner) Do(_ context.Context, method, path string, _ any) error {
	r.calls = append(r.calls, []string{method, path})
	if r.code != 0 {
		return errors.New("GitHub API failure")
	}
	return nil
}

func TestExecuteRerunAndDeduplicate(t *testing.T) {
	stateDir := t.TempDir()
	writeObservation(t, stateDir)
	plan := validPlan()
	runner := &fakeRunner{}
	result, err := Execute(t.Context(), plan, stateDir, WriteActions, runner)
	if err != nil {
		t.Fatalf("Execute(rerun) failed: %v", err)
	}
	if result.Record["status"] != "succeeded" || len(runner.calls) != 1 {
		t.Fatalf("result=%#v calls=%v", result, runner.calls)
	}
	duplicate, err := Execute(t.Context(), plan, stateDir, WriteActions, runner)
	if err != nil {
		t.Fatalf("Execute(duplicate) failed: %v", err)
	}
	if duplicate.Record["status"] != "skipped-duplicate" || len(runner.calls) != 1 {
		t.Fatalf("duplicate=%#v calls=%v", duplicate, runner.calls)
	}
	if got := strings.Join(runner.calls[0], " "); got != "POST /repos/snapcrafters/example/actions/runs/111/rerun-failed-jobs" {
		t.Fatalf("call=%s", got)
	}
}

func TestDryRunNeverCallsRunner(t *testing.T) {
	runner := &fakeRunner{}
	result, err := Execute(t.Context(), validPlan(), t.TempDir(), DryRun, runner)
	if err != nil {
		t.Fatalf("Execute(dry-run) failed: %v", err)
	}
	if result.Record["status"] != "planned" || len(runner.calls) != 0 {
		t.Fatalf("result=%#v calls=%v", result, runner.calls)
	}
}

func TestRerunAllowlistRejectsForgedPlans(t *testing.T) {
	cases := map[string]func(map[string]any){"endpoint": func(plan map[string]any) { plan["api_endpoint"] = "/forged" }, "role": func(plan map[string]any) { plan["workflow_role"] = "pull-request" }, "generic evidence": func(plan map[string]any) {
		plan["classification"].(map[string]any)["evidence"] = []any{"Process completed with exit code 1"}
	}, "deterministic contradiction": func(plan map[string]any) {
		plan["classification"].(map[string]any)["evidence"] = []any{"snapcraft.yaml failed schema validation"}
	}, "dedupe": func(plan map[string]any) { plan["dedupe_key"] = "fresh" }}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			stateDir := t.TempDir()
			writeObservation(t, stateDir)
			plan := validPlan()
			mutate(plan)
			runner := &fakeRunner{}
			if _, err := Execute(t.Context(), plan, stateDir, WriteActions, runner); err == nil {
				t.Fatal("expected rejection")
			}
			if len(runner.calls) != 0 {
				t.Fatalf("unexpected calls: %v", runner.calls)
			}
		})
	}
}

func TestTokenatorParseErrorsBlockWrites(t *testing.T) {
	stateDir := t.TempDir()
	writeValue(t, filepath.Join(stateDir, "observations", "observation-1.json"), map[string]any{
		"collected_at": "2026-07-29T00:00:00Z", "repository_source": "snapcrafters/tokenator:tokenator.yaml",
		"tokenator_repositories": []string{"example"},
		"config_errors":          []any{map[string]any{"scope": "parse", "message": "invalid entry"}},
		"failed_runs":            []any{map[string]any{"repo": "snapcrafters/example", "id": 111, "status": "completed", "conclusion": "failure", "role": "update"}},
	})
	runner := &fakeRunner{}
	if _, err := Execute(t.Context(), validPlan(), stateDir, WriteActions, runner); err == nil || !strings.Contains(err.Error(), "provenance") {
		t.Fatalf("expected provenance rejection, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("unexpected write call: %v", runner.calls)
	}
}

func TestRetryBudgetBlocksOrdinaryRerun(t *testing.T) {
	stateDir := t.TempDir()
	writeObservation(t, stateDir)
	writeValue(t, filepath.Join(stateDir, "state.json"), map[string]any{"retry_budget": map[string]any{"workflow-rerun:snapcrafters/example:111": map[string]any{"limit": 1, "used": 1}}})
	runner := &fakeRunner{}
	if _, err := Execute(t.Context(), validPlan(), stateDir, WriteActions, runner); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("err=%v", err)
	}
}

func TestMalformedStateBlocksWrite(t *testing.T) {
	stateDir := t.TempDir()
	writeObservation(t, stateDir)
	if err := os.WriteFile(filepath.Join(stateDir, "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("write malformed state: %v", err)
	}
	runner := &fakeRunner{}
	if _, err := Execute(t.Context(), validPlan(), stateDir, WriteActions, runner); err == nil || !strings.Contains(err.Error(), "load retry state") {
		t.Fatalf("expected corrupt state error, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("unexpected write call: %v", runner.calls)
	}
}

func TestMalformedLatestObservationBlocksWrite(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "observations", "observation-1.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create observation directory: %v", err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatalf("write malformed observation: %v", err)
	}
	runner := &fakeRunner{}
	if _, err := Execute(t.Context(), validPlan(), stateDir, WriteActions, runner); err == nil || !strings.Contains(err.Error(), "load current observation") {
		t.Fatalf("expected corrupt observation error, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("unexpected write call: %v", runner.calls)
	}
}

func TestExecuteStopsWhenContextIsAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Execute(ctx, validPlan(), t.TempDir(), WriteActions, &fakeRunner{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestInterruptedWriteIsRecordedAndBlocksDuplicateRetry(t *testing.T) {
	stateDir := t.TempDir()
	writeObservation(t, stateDir)
	ctx, cancel := context.WithCancel(t.Context())
	result, err := Execute(ctx, validPlan(), stateDir, WriteActions, cancellingRunner{cancel: cancel})
	if !errors.Is(err, context.Canceled) || result.Record["status"] != "indeterminate" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	runner := &fakeRunner{}
	retry, err := Execute(t.Context(), validPlan(), stateDir, WriteActions, runner)
	if err != nil {
		t.Fatalf("Execute(retry) failed: %v", err)
	}
	if retry.Record["status"] != "skipped-duplicate" || len(runner.calls) != 0 {
		t.Fatalf("retry=%#v calls=%v", retry, runner.calls)
	}
}

func TestUpdateScriptFlakeEvidenceIsCaseSensitiveAndUnicodeWhitespaceSafe(t *testing.T) {
	if !hasUpdateScriptFlakeEvidence([]string{"update-script\u00a0:", "Process completed with exit code 1"}) {
		t.Fatal("expected exact update-script step with non-breaking space to match")
	}
	if hasUpdateScriptFlakeEvidence([]string{"Update-Script:", "Process completed with exit code 1"}) {
		t.Fatal("mixed-case step must not match the exact workflow step policy")
	}
}

func validPlan() map[string]any {
	return map[string]any{"schema_version": 1, "repo": "snapcrafters/example", "action": "rerun", "inventory_collected_at": "2026-07-29T00:00:00Z", "dedupe_key": "workflow-rerun:snapcrafters/example:111", "run_id": "111", "workflow_role": "update", "api_endpoint": "/repos/snapcrafters/example/actions/runs/111/rerun-failed-jobs", "classification": map[string]any{"class": "transient-infra", "confidence": "high", "safe_to_automate": true, "evidence": []any{"codeload.github.com returned HTTP 503"}}}
}
func writeObservation(t *testing.T, stateDir string) {
	t.Helper()
	writeValue(t, filepath.Join(stateDir, "observations", "observation-1.json"), map[string]any{"collected_at": "2026-07-29T00:00:00Z", "repository_source": "snapcrafters/tokenator:tokenator.yaml", "tokenator_repositories": []string{"example"}, "config_errors": []any{}, "failed_runs": []any{map[string]any{"repo": "snapcrafters/example", "id": 111, "status": "completed", "conclusion": "failure", "role": "update"}}})
}
func writeValue(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create fixture directory: %v", err)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
}
