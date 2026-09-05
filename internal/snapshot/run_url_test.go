package snapshot

import "testing"

func TestWorkflowRunAttemptURL(t *testing.T) {
	for _, test := range []struct {
		name string
		run  WorkflowRun
		want string
	}{
		{name: "large run ID", run: WorkflowRun{Repository: "snapcrafters/audacity", ID: 33958786670, Attempt: 2}, want: "https://github.com/snapcrafters/audacity/actions/runs/33958786670/attempts/2"},
		{name: "missing attempt", run: WorkflowRun{Repository: "snapcrafters/audacity", ID: 33958786670}},
		{name: "missing run", run: WorkflowRun{Repository: "snapcrafters/audacity", Attempt: 2}},
		{name: "unsafe repository", run: WorkflowRun{Repository: "snapcrafters/audacity?bad", ID: 42, Attempt: 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.run.AttemptURL(); got != test.want {
				t.Fatalf("AttemptURL()=%q, want %q", got, test.want)
			}
		})
	}
}
