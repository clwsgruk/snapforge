package dashboard

import (
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

type actionSourceFixture struct{ source string }

func (actionSourceFixture) Executions(int) ([]execution.Projection, error) { return nil, nil }
func (p actionSourceFixture) ActionSourceURL(_, _, _ string) string        { return p.source }

func TestActionSourcesNeverGuessWhenExecutionEvidenceIsMissing(t *testing.T) {
	actions := []harness.ActionItem{{ID: "pending", State: harness.ActionPending, ExecutionID: "original"}, {ID: "decided", State: harness.ActionApproved}}
	for _, provider := range []ExecutionProvider{nil, actionSourceFixture{}} {
		sources := New(repository{}, provider).actionSources(actions)
		if source, ok := sources["pending"]; !ok || source != "" || len(sources) != 1 {
			t.Fatalf("unavailable sources=%v, want explicit empty pending source only", sources)
		}
	}
}

func TestCurrentPinsFailedRunWithoutMutatingObservation(t *testing.T) {
	observed := snapshot.EmptySnapshot()
	observed.FailedRuns = []snapshot.WorkflowRun{{Repository: "snapcrafters/example", ID: 42, Attempt: 2, URL: "https://github.com/snapcrafters/example/actions/runs/42"}}
	view, err := New(repository{snapshot: observed}).Current(t.Context())
	if err != nil {
		t.Fatalf("load dashboard: %v", err)
	}
	if view.FailedRuns[0].URL != observed.FailedRuns[0].URL+"/attempts/2" {
		t.Fatalf("failed-run URL=%q, want observed attempt 2", view.FailedRuns[0].URL)
	}
}
