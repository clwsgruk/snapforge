package triage

import (
	"context"
	"testing"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
)

type captureRunner struct{ inputs []agent.RunInput }

func (r *captureRunner) Run(_ context.Context, input agent.RunInput) (agent.Result, error) {
	r.inputs = append(r.inputs, input)

	return agent.Result{Disposition: "unknown"}, nil
}

func TestClassificationAgentEvidenceIsIsolatedPerObservationAndJob(t *testing.T) {
	runner := &captureRunner{}
	classifier := AgentClassifier{Runner: runner, WorkspaceRoot: t.TempDir(), OutputRoot: t.TempDir()}

	input := Input{Finding: observation.Finding{ID: "finding", Repository: "snapcrafters/example", ObservationRef: "observation-1"}, JobID: "1", BaseSHA: "sha"}
	for i := range 3 {
		_, classifyErr := classifier.Classify(t.Context(), input)
		if classifyErr != nil {
			t.Fatalf("classify job %s: %v", input.JobID, classifyErr)
		}

		if i == 0 {
			input.JobID = "2"
		} else {
			input.Finding.ObservationRef = "observation-2"
		}
	}

	for i, left := range runner.inputs {
		for j, right := range runner.inputs {
			if i == j {
				continue
			}

			if left.Workspace == right.Workspace || left.OutputDirectory == right.OutputDirectory || left.Task.ExecutionID == right.Task.ExecutionID {
				t.Fatalf("classification directories collide: %+v %+v", left, right)
			}
		}
	}
}
