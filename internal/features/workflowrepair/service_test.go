package workflowrepair

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"workflow_filename_drift": []any{map[string]any{"repo": "snapcrafters/example", "role": "update", "path": ".github/workflows/sync-upstream.yml", "expected_path": ".github/workflows/sync-version-with-upstream.yml"}}})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), Options{StateDir: stateDir})
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 || result.Records[0]["status"] != "planned" {
		t.Fatalf("result=%#v", result)
	}
	entries, err := os.ReadDir(filepath.Join(stateDir, "actions"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
}
func TestRemediationBase(t *testing.T) {
	if got := remediationBase([]map[string]any{{"target_base": "2404"}}, "main"); got != "2404" {
		t.Fatal(got)
	}
	if got := remediationBase([]map[string]any{{}}, "main"); got != "main" {
		t.Fatal(got)
	}
}
