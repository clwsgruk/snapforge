package remediation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDryRunPromptPreservesWriteBoundary(t *testing.T) {
	options := fixtureOptions(t)
	promptPath := filepath.Join(t.TempDir(), "prompt.md")
	options.OutputPrompt = promptPath
	stdout, stderr, code, err := Run(t.Context(), options)
	if err != nil {
		t.Fatalf("Run(dry-run) failed: %v", err)
	}
	if code != 0 || stderr != "" || !strings.Contains(stdout, "DRY RUN: Codex was not launched") || !strings.Contains(stdout, "Write PRs enabled: false") {
		t.Fatalf("stdout=%q stderr=%q code=%d", stdout, stderr, code)
	}
	prompt, err := os.ReadFile(promptPath)
	if err != nil {
		t.Fatalf("read generated prompt: %v", err)
	}
	for _, wanted := range []string{"PR creation/write approval (--write-prs): false", "do not commit, do not push, do not create a PR", "Do not call gh pr create", "snapcrafters/needs-fix:candidate", "@jnsgruk"} {
		if !strings.Contains(string(prompt), wanted) {
			t.Errorf("missing %q", wanted)
		}
	}
}
func TestWriteApprovalChangesPromptOnlyWithoutExecute(t *testing.T) {
	options := fixtureOptions(t)
	options.WritePullRequests = true
	stdout, _, _, err := Run(t.Context(), options)
	if err != nil {
		t.Fatalf("Run(write-approved dry-run) failed: %v", err)
	}
	if !strings.Contains(stdout, "Write PRs enabled: true") || !strings.Contains(stdout, "DRY RUN") {
		t.Fatalf("stdout=%q", stdout)
	}
}
func fixtureOptions(t *testing.T) Options {
	t.Helper()
	directory := t.TempDir()
	classification := filepath.Join(directory, "classification.json")
	plan := filepath.Join(directory, "plan.json")
	write := func(path string, value any) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal fixture for %s: %v", path, err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write fixture %s: %v", path, err)
		}
	}
	write(classification, map[string]any{"repo": "snapcrafters/needs-fix", "run_url": "https://example/run", "workflow_role": "update", "class": "snap-recipe-breakage", "confidence": "high", "recommended_action": "remediation-pr-needed", "safe_to_automate": false, "root_cause_summary": "broken", "evidence": []string{"error"}})
	write(plan, map[string]any{"repo": "snapcrafters/needs-fix", "action": "remediation-pr-needed", "target_base": "candidate"})
	return Options{Repository: "snapcrafters/needs-fix", ClassificationPath: classification, ActionPlanPath: plan, StateDir: directory, Agent: "codex", Model: "gpt-test"}
}
