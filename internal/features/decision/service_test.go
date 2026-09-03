package decision

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestDecisionFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "..", "fixtures", "decisions")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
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
				t.Fatal(readErr)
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
				data, _ = json.Marshal(classification)
				classificationPath = filepath.Join(stateDir, "classification.json")
				if err := os.WriteFile(classificationPath, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if state, err := os.ReadFile(filepath.Join(caseDir, "state.json")); err == nil {
				if err := os.WriteFile(filepath.Join(stateDir, "state.json"), state, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := DecideFile(classificationPath, stateDir, false)
			if err != nil {
				t.Fatal(err)
			}
			assertSubset(t, expected, result.Plan, "$")
		})
	}
}

func TestIndeterminateActionBlocksAnotherAutomatedDecision(t *testing.T) {
	stateDir := t.TempDir()
	actionsDir := filepath.Join(stateDir, "actions")
	if err := os.MkdirAll(actionsDir, 0o750); err != nil {
		t.Fatal(err)
	}
	record := []byte(`{"dedupe_key":"workflow-rerun:snapcrafters/example:111","status":"indeterminate"}`)
	if err := os.WriteFile(filepath.Join(actionsDir, "action.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked, err := blockedDedupeKeys(stateDir, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !blocked["workflow-rerun:snapcrafters/example:111"] {
		t.Fatal("indeterminate remote outcome must block another automated decision")
	}
}

func TestMalformedStateStopsDecision(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	classification := filepath.Join("..", "..", "..", "fixtures", "decisions", "transient-high", "classification.json")
	if _, err := DecideFile(classification, stateDir, false); err == nil {
		t.Fatal("expected malformed retry state to stop the decision")
	}
}

func TestWritePlanUsesDedupeIdentity(t *testing.T) {
	stateDir := t.TempDir()
	first, err := writePlan(stateDir, map[string]any{"repo": "snapcrafters/example", "action": "comment-testing-issue", "dedupe_key": "testing-issue-comment:snapcrafters/example:1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := writePlan(stateDir, map[string]any{"repo": "snapcrafters/example", "action": "comment-testing-issue", "dedupe_key": "testing-issue-comment:snapcrafters/example:2"})
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("action plan path collision: %s", first)
	}
}

func readFixture(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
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
	leftJSON, _ := json.Marshal(left)
	rightJSON, _ := json.Marshal(right)
	var leftValue, rightValue any
	_ = json.Unmarshal(leftJSON, &leftValue)
	_ = json.Unmarshal(rightJSON, &rightValue)
	return reflect.DeepEqual(leftValue, rightValue)
}
