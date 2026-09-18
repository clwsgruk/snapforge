package collection

import (
	"encoding/json"
	"testing"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestEmptyInventoryProjectsAsJSONArray(t *testing.T) {
	runs, err := encodeInventory([]snapshot.WorkflowRun(nil))
	if err != nil {
		t.Fatalf("encode runs: %v", err)
	}

	workflows, err := encodeInventory([]snapshot.Workflow(nil))
	if err != nil {
		t.Fatalf("encode workflows: %v", err)
	}

	for name, inventory := range map[string][]any{"runs": runs, "workflows": workflows} {
		data, err := json.Marshal(inventory)
		if err != nil || string(data) != "[]" {
			t.Errorf("%s inventory JSON = %s, error = %v; want [], nil", name, data, err)
		}
	}

	decodedRuns, err := convertJSONItems[snapshot.WorkflowRun]([]map[string]any(nil))
	if err != nil || decodedRuns == nil || len(decodedRuns) != 0 {
		t.Errorf("decode empty runs = %#v, error = %v; want nonnil empty slice, nil", decodedRuns, err)
	}

	decodedPRs, err := convertJSONItems[snapshot.PullRequest]([]map[string]any(nil))
	if err != nil || decodedPRs == nil || len(decodedPRs) != 0 {
		t.Errorf("decode empty pull requests = %#v, error = %v; want nonnil empty slice, nil", decodedPRs, err)
	}
}
