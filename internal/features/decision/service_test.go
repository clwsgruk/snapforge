package decision

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	statepkg "github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

func TestDecisionFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "..", "fixtures", "decisions")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read decision fixtures: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		t.Run(entry.Name(), func(t *testing.T) {
			caseDir := filepath.Join(root, entry.Name())
			expected := readFixture(t, filepath.Join(caseDir, "expected.json"))
			stateDir := t.TempDir()
			classificationPath := filepath.Join(caseDir, "classification.json")
			data, readErr := os.ReadFile(classificationPath)
			if readErr != nil {
				t.Fatalf("read classification fixture: %v", readErr)
			}
			var classification map[string]any
			if json.Unmarshal(data, &classification) == nil && classification != nil {
				facts, _ := classification["source_facts"].(map[string]any)
				if facts == nil {
					facts = map[string]any{}
					classification["source_facts"] = facts
				}
				defaults := map[string]any{"tokenator_monitored": true, "repository_source": "snapcrafters/tokenator:tokenator.yaml", "inventory_collected_at": "2026-07-29T00:00:00Z"}
				for key, value := range defaults {
					if _, ok := facts[key]; !ok {
						facts[key] = value
					}
				}
				data, err = json.Marshal(classification)
				if err != nil {
					t.Fatalf("marshal normalized classification: %v", err)
				}
				classificationPath = filepath.Join(stateDir, "classification.json")
				if err := os.WriteFile(classificationPath, data, 0o600); err != nil {
					t.Fatalf("write normalized classification: %v", err)
				}
			}
			if state, err := os.ReadFile(filepath.Join(caseDir, "state.json")); err == nil {
				if err := os.WriteFile(filepath.Join(stateDir, "state.json"), state, 0o600); err != nil {
					t.Fatalf("copy state fixture: %v", err)
				}
			}
			result, err := DecideFile(classificationPath, stateDir, false)
			if err != nil {
				t.Fatalf("DecideFile() failed: %v", err)
			}
			assertSubset(t, expected, result.Plan, "$")
		})
	}
}

func TestIndeterminateActionBlocksAnotherAutomatedDecision(t *testing.T) {
	stateDir := t.TempDir()
	actionsDir := filepath.Join(stateDir, "actions")
	if err := os.MkdirAll(actionsDir, 0o750); err != nil {
		t.Fatalf("create actions directory: %v", err)
	}
	record := []byte(`{"dedupe_key":"workflow-rerun:snapcrafters/example:111","status":"indeterminate"}`)
	if err := os.WriteFile(filepath.Join(actionsDir, "action-record.json"), record, 0o600); err != nil {
		t.Fatalf("write action history: %v", err)
	}
	store, err := statepkg.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	defer func() { _ = store.Close() }()
	blocked, err := blockedDedupeKeys(store, map[string]any{})
	if err != nil {
		t.Fatalf("blockedDedupeKeys() failed: %v", err)
	}
	if !blocked["workflow-rerun:snapcrafters/example:111"] {
		t.Fatal("indeterminate remote outcome must block another automated decision")
	}
}

func TestMalformedStateStopsDecision(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("write malformed state: %v", err)
	}
	classification := filepath.Join("..", "..", "..", "fixtures", "decisions", "transient-high", "classification.json")
	if _, err := DecideFile(classification, stateDir, false); err == nil {
		t.Fatal("expected malformed retry state to stop the decision")
	}
}

func TestWritePlanUsesDedupeIdentity(t *testing.T) {
	stateDir := t.TempDir()
	store, err := statepkg.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	defer func() { _ = store.Close() }()
	first, err := writePlan(store, map[string]any{"repo": "snapcrafters/example", "action": "comment-testing-issue", "dedupe_key": "testing-issue-comment:snapcrafters/example:1"})
	if err != nil {
		t.Fatalf("first writePlan() failed: %v", err)
	}
	second, err := writePlan(store, map[string]any{"repo": "snapcrafters/example", "action": "comment-testing-issue", "dedupe_key": "testing-issue-comment:snapcrafters/example:2"})
	if err != nil {
		t.Fatalf("second writePlan() failed: %v", err)
	}
	if first == second {
		t.Fatalf("action plan path collision: %s", first)
	}
}

func readFixture(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return value
}
func assertSubset(t *testing.T, expected, actual any, path string) {
	t.Helper()
	switch wanted := expected.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			t.Fatalf("%s: not an object", path)
		}
		keys := make([]string, 0, len(wanted))
		for key := range wanted {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value, ok := got[key]
			if !ok {
				t.Fatalf("%s.%s missing", path, key)
			}
			assertSubset(t, wanted[key], value, path+"."+key)
		}
	default:
		if !jsonEqual(expected, actual) {
			t.Fatalf("%s: want %#v, got %#v", path, expected, actual)
		}
	}
}

func jsonEqual(left, right any) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}
