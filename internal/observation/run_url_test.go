package observation

import "testing"

func TestWorkflowRunAttemptURL(t *testing.T) {
	run := WorkflowRun{Repository: "snapcrafters/repo.name-1", ID: 33958786670, Attempt: 2}
	if got := run.AttemptURL(); got != "https://github.com/snapcrafters/repo.name-1/actions/runs/33958786670/attempts/2" {
		t.Fatalf("attempt URL = %q", got)
	}

	for _, tc := range []struct {
		repo    string
		id      int64
		attempt int
	}{
		{"owner/repo", 0, 2},
		{"owner/repo", -1, 2},
		{"owner/repo", 42, 0},
		{"owner/repo", 42, -1},
		{"", 42, 2},
		{"/repo", 42, 2},
		{"owner/", 42, 2},
		{"owner/repo/extra", 42, 2},
		{"owner/repo?bad", 42, 2},
		{"-owner/repo", 42, 2},
		{"owner/.github", 42, 2},
	} {
		invalid := WorkflowRun{Repository: tc.repo, ID: tc.id, Attempt: tc.attempt}
		if got := invalid.AttemptURL(); got != "" {
			t.Errorf("invalid coordinates %+v gave %q", tc, got)
		}
	}
}
