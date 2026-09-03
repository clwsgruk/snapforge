package workflowrepair

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

func TestGroupRejectsUntrustedAndIncompleteDrift(t *testing.T) {
	groups := Group(map[string]any{"workflow_filename_drift": []any{map[string]any{"repo": "snapcrafters/example", "path": ".github/workflows/sync-upstream.yml", "expected_path": ".github/workflows/sync-version-with-upstream.yml"}, map[string]any{"repo": "other/example", "path": ".github/workflows/sync-upstream.yml", "expected_path": ".github/workflows/sync-version-with-upstream.yml"}, map[string]any{"repo": "snapcrafters/forged", "path": "../../secret", "expected_path": "safe"}}})
	if len(groups) != 1 || len(groups["snapcrafters/example"]) != 1 {
		t.Fatalf("groups=%#v", groups)
	}
}
func TestDryRunWritesActionRecord(t *testing.T) {
	stateDir := t.TempDir()
	path := filepath.Join(stateDir, "observations", "observation-1.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create observation directory: %v", err)
	}
	data, err := json.Marshal(map[string]any{"workflow_filename_drift": []any{map[string]any{"repo": "snapcrafters/example", "role": "update", "path": ".github/workflows/sync-upstream.yml", "expected_path": ".github/workflows/sync-version-with-upstream.yml"}}})
	if err != nil {
		t.Fatalf("marshal observation: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write observation: %v", err)
	}
	result, err := Run(t.Context(), Options{StateDir: stateDir})
	if err != nil {
		t.Fatalf("Run() failed: %v", err)
	}
	if result.Count != 1 || result.Records[0]["status"] != "planned" {
		t.Fatalf("result=%#v", result)
	}
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	defer func() { _ = store.Close() }()
	entries, err := store.AuditLog(t.Context(), 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("audit entries=%v err=%v", entries, err)
	}
}
func TestRemediationBase(t *testing.T) {
	if got := remediationBase([]map[string]any{{"target_base": "2404"}}, "main"); got != "2404" {
		t.Fatalf("remediationBase() = %q, want %q", got, "2404")
	}
	if got := remediationBase([]map[string]any{{}}, "main"); got != "main" {
		t.Fatalf("remediationBase() fallback = %q, want %q", got, "main")
	}
}

func TestRunReportsDatabaseErrors(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(stateDir, "monitor.db"), 0o700); err != nil {
		t.Fatalf("create database obstruction: %v", err)
	}
	if _, err := Run(t.Context(), Options{StateDir: stateDir}); err == nil {
		t.Fatal("Run() succeeded with an unreadable database, want an error")
	}
}
