package collection

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestCollectionTypedProjectionPreservesNumericIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   int64
	}{
		{name: "ordinary identity", id: 32958248855},
		{name: "large identity", id: 9007199254740993},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs, err := encodeInventory([]observation.WorkflowRun{{ID: tc.id, WorkflowID: tc.id, Attempt: 2}})
			if err != nil || len(runs) != 1 {
				t.Fatalf("encode runs: count %d, error %v", len(runs), err)
			}

			run, ok := runs[0].(map[string]any)
			if !ok {
				t.Fatalf("run type = %T, want map", runs[0])
			}

			decoded, err := convertJSONItems[observation.WorkflowRun]([]map[string]any{run})
			if err != nil || len(decoded) != 1 {
				t.Fatalf("decode runs: count %d, error %v", len(decoded), err)
			}

			if decoded[0].ID != tc.id || decoded[0].WorkflowID != tc.id || decoded[0].Attempt != 2 {
				t.Errorf("run roundtrip = %+v, want exact run/workflow %d attempt 2", decoded[0], tc.id)
			}

			workflows, err := encodeInventory([]observation.Workflow{{ID: tc.id}})
			if err != nil || len(workflows) != 1 {
				t.Fatalf("encode workflows: count %d, error %v", len(workflows), err)
			}

			workflow, ok := workflows[0].(map[string]any)
			if !ok {
				t.Fatalf("workflow type = %T, want map", workflows[0])
			}

			value, err := decodeWorkflow(workflow)
			if err != nil || value.ID != tc.id {
				t.Errorf("workflow roundtrip ID = %d, error %v; want %d, nil", value.ID, err, tc.id)
			}
		})
	}
}
