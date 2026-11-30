package observation

import "testing"

func TestWorkflowRunAttemptURL(t *testing.T) {
	for _, test := range []struct {
		name string
		run  WorkflowRun
		want string
	}{
		{
			name: "large run ID",
			run:  WorkflowRun{Repository: "snapcrafters/audacity", ID: 33958786670, Attempt: 2},
			want: "https://github.com/snapcrafters/audacity/actions/runs/33958786670/attempts/2",
		},
		{
			name: "missing attempt",
			run:  WorkflowRun{Repository: "snapcrafters/audacity", ID: 33958786670, Attempt: 0},
			want: "",
		},
		{
			name: "missing run",
			run:  WorkflowRun{Repository: "snapcrafters/audacity", ID: 0, Attempt: 2},
			want: "",
		},
		{
			name: "unsafe repository",
			run:  WorkflowRun{Repository: "snapcrafters/audacity?bad", ID: 42, Attempt: 2},
			want: "",
		},
		{
			name: "negative run",
			run:  WorkflowRun{Repository: "owner/repo", ID: -1, Attempt: 2},
			want: "",
		},
		{
			name: "negative attempt",
			run:  WorkflowRun{Repository: "owner/repo", ID: 42, Attempt: -1},
			want: "",
		},
		{
			name: "missing repository",
			run:  WorkflowRun{Repository: "", ID: 42, Attempt: 2},
			want: "",
		},
		{
			name: "missing owner",
			run:  WorkflowRun{Repository: "/repo", ID: 42, Attempt: 2},
			want: "",
		},
		{
			name: "missing project",
			run:  WorkflowRun{Repository: "owner/", ID: 42, Attempt: 2},
			want: "",
		},
		{
			name: "extra segment",
			run:  WorkflowRun{Repository: "owner/repo/extra", ID: 42, Attempt: 2},
			want: "",
		},
		{
			name: "accepted punctuation",
			run:  WorkflowRun{Repository: "owner/repo.name-1", ID: 42, Attempt: 2},
			want: "https://github.com/owner/repo.name-1/actions/runs/42/attempts/2",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.run.AttemptURL(); got != test.want {
				t.Fatalf("AttemptURL()=%q, want %q", got, test.want)
			}
		})
	}
}
