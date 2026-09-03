package classification

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClassifierChainOrder(t *testing.T) {
	expected := []string{"disabled-workflow", "config-error", "open-pr-inventory", "testing-issue", "six-hour-timeout", "codeload-download", "snapcraft-internal-error", "launchpad-git-service-unavailable", "remote-build-missing-artifact", "generic-exit"}
	if !equalStrings(ClassifierChain, expected) {
		t.Fatalf("chain = %v", ClassifierChain)
	}
}

func TestClassifierFixtures(t *testing.T) {
	cases := map[string]string{"classify-generic-exit": "generic-exit", "classify-release-timeout": "six-hour-timeout", "classify-missing-snap": "remote-build-missing-artifact", "classify-codeload-action-download": "codeload-download"}
	for name, classifier := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", name+".json"))
			if err != nil {
				t.Fatalf("read classifier fixture %q: %v", name, err)
			}
			var fixture map[string]any
			if err := json.Unmarshal(data, &fixture); err != nil {
				t.Fatalf("decode classifier fixture %q: %v", name, err)
			}
			observation := fixture["observation"].(map[string]any)
			finding := map[string]any{"finding_type": "failed-run", "repo": observation["repo"], "run_url": observation["run_url"], "workflow_role": observation["workflow_role"], "observation": observation}
			result := ClassifyDeterministically(finding)
			if result == nil {
				t.Fatal("no classification")
			}
			if result.Name != classifier {
				t.Fatalf("classifier=%s", result.Name)
			}
			expected := fixture["expected_classification"].(map[string]any)
			for _, key := range []string{"class", "confidence", "recommended_action", "safe_to_automate", "needs_human"} {
				if result.Record[key] != expected[key] {
					t.Errorf("%s: want %v got %v", key, expected[key], result.Record[key])
				}
			}
		})
	}
}

func TestJudgmentFindingsReachAgent(t *testing.T) {
	for _, name := range []string{"classify-store-policy", "classify-auth-later-success", "classify-auth-no-history"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", name+".json"))
		if err != nil {
			t.Fatalf("read judgment fixture %q: %v", name, err)
		}
		var fixture map[string]any
		if err := json.Unmarshal(data, &fixture); err != nil {
			t.Fatalf("decode judgment fixture %q: %v", name, err)
		}
		observation := fixture["observation"].(map[string]any)
		result := ClassifyDeterministically(map[string]any{"finding_type": "failed-run", "repo": observation["repo"], "run_url": observation["run_url"], "workflow_role": observation["workflow_role"], "observation": observation})
		if result != nil {
			t.Errorf("%s claimed by %s", name, result.Name)
		}
	}
}

func TestInternalErrorPolicy(t *testing.T) {
	cases := map[string]string{"BadRequest()": "transient-infra", "NotFound()": "transient-infra", "SSLEOFError()": "transient-infra", "ContentDecodingError()": "transient-infra", "ChunkedEncodingError(IncompleteRead())": "transient-infra", "MissingSchema()": "transient-infra", "KeyError('parts')": "transient-probable"}
	for evidence, class := range cases {
		finding := map[string]any{"finding_type": "failed-run", "repo": "snapcrafters/example", "workflow_role": "release-to-candidate", "observation": map[string]any{"details": map[string]any{"failed_log_excerpt": []any{"snapcraft internal error: " + evidence}}}}
		result := ClassifyDeterministically(finding)
		if result == nil || result.Name != "snapcraft-internal-error" || result.Record["class"] != class {
			t.Errorf("%s => %#v", evidence, result)
		}
	}
}
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
