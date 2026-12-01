package collection

import (
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestLatestRunsByKind(t *testing.T) {
	for _, test := range []struct {
		name                   string
		runs                   []observation.WorkflowRun
		wantFailed, wantActive []int64
	}{
		{
			name: "failure remains during active run",
			runs: []observation.WorkflowRun{
				{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "failure", CreatedAt: "2026-06-01T10:00:00Z"},
				{Repository: "snapcrafters/example", ID: 11, Name: "Release", Status: "in_progress", CreatedAt: "2026-06-01T11:00:00Z"},
			},
			wantFailed: []int64{10},
			wantActive: []int64{11},
		},
		{
			name: "active run supersedes cancellation",
			runs: []observation.WorkflowRun{
				{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-06-01T10:00:00Z"},
				{Repository: "snapcrafters/example", ID: 11, Name: "Release", Status: "in_progress", CreatedAt: "2026-06-01T11:00:00Z"},
			},
			wantActive: []int64{11},
		},
		{
			name: "cancellation remains without active run",
			runs: []observation.WorkflowRun{
				{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-06-01T10:00:00Z"},
			},
			wantFailed: []int64{10},
		},
		{
			name: "newer created success resolves failure",
			runs: []observation.WorkflowRun{
				{Repository: "snapcrafters/example", ID: 10, Name: "Update", Conclusion: "failure", CreatedAt: "2026-06-01T10:00:00Z", UpdatedAt: "2026-06-01T13:00:00Z"},
				{Repository: "snapcrafters/example", ID: 11, Name: "Update", Conclusion: "success", CreatedAt: "2026-06-01T11:00:00Z", UpdatedAt: "2026-06-01T11:05:00Z"},
			},
		},
		{
			name: "release paths remain distinct",
			runs: []observation.WorkflowRun{
				{Repository: "snapcrafters/example", ID: 30, Name: "Release content", Path: ".github/workflows/release-content.yml", Conclusion: "success", CreatedAt: "2026-06-01T12:05:00Z"},
				{Repository: "snapcrafters/example", ID: 40, Name: "Release SDK", Path: ".github/workflows/release-sdk.yml", Conclusion: "failure", CreatedAt: "2026-06-01T12:00:00Z"},
			},
			wantFailed: []int64{40},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var failedIDs, activeIDs []int64
			for _, run := range latestFailingRunsByKind(test.runs) {
				failedIDs = append(failedIDs, run.ID)
			}

			for _, run := range latestInProgressRunsByKind(test.runs) {
				activeIDs = append(activeIDs, run.ID)
			}

			if !slices.Equal(failedIDs, test.wantFailed) {
				t.Errorf("failed run IDs = %v, want %v", failedIDs, test.wantFailed)
			}

			if !slices.Equal(activeIDs, test.wantActive) {
				t.Errorf("active run IDs = %v, want %v", activeIDs, test.wantActive)
			}
		})
	}
}

func TestIssueCommentCallForTestingIsCandidateRelease(t *testing.T) {
	role := inferWorkflowRole(
		".github/workflows/promote-to-stable.yml",
		"Promote",
		"issue_comment",
		"Call for testing `example` on channel `latest/candidate`",
	)
	if role != "release-to-candidate" {
		t.Fatalf("expected release-to-candidate, got %q", role)
	}
}

func TestWorkflowFilenameDriftOnlyRecognisesKnownAliases(t *testing.T) {
	workflows := []observation.Workflow{
		{Repository: "snapcrafters/example", Path: ".github/workflows/release-to-candidate.yaml", Name: "Release", State: "active"},
		{Repository: "snapcrafters/example-sdk", Path: ".github/workflows/release-sdk.yml", Name: "Release SDK", State: "active"},
	}

	drift := workflowFilenameDrift(workflows)
	if len(drift) != 1 || drift[0].ExpectedPath != ".github/workflows/release-to-candidate.yml" {
		t.Fatalf("unexpected drift: %#v", drift)
	}
}

func TestPullRequestRunMatchesOpenPullRequestHeadSHA(t *testing.T) {
	runs := []observation.WorkflowRun{{Repository: "snapcrafters/example", ID: 50, Name: "PR", Event: "pull_request", HeadSHA: "abc123"}}
	pullRequests := []observation.PullRequest{{Repository: "snapcrafters/example", Number: 7, HeadSHA: "abc123"}}

	current := runsForOpenPullRequests(runs, pullRequests, true)
	if len(current) != 1 || current[0].ID != 50 {
		t.Fatalf("expected head-SHA match, got %#v", current)
	}
}

func TestPullRequestRunAdmission(t *testing.T) {
	pullRequests := []observation.PullRequest{{Number: 7, Head: "feature", HeadSHA: "abc123"}}
	for _, test := range []struct {
		name     string
		run      observation.WorkflowRun
		complete bool
		wantIDs  []int64
	}{
		{name: "head SHA", run: observation.WorkflowRun{ID: 50, Event: "pull_request", HeadSHA: "abc123"}, complete: true, wantIDs: []int64{50}},
		{name: "PR number", run: observation.WorkflowRun{ID: 50, Event: "pull_request", PullRequests: []struct {
			Number int `json:"number"`
		}{{Number: 7}}}, complete: true, wantIDs: []int64{50}},
		{name: "head branch", run: observation.WorkflowRun{ID: 50, Event: "pull_request", HeadBranch: "feature"}, complete: true, wantIDs: []int64{50}},
		{name: "closed PR", run: observation.WorkflowRun{ID: 50, Event: "pull_request", HeadSHA: "closed"}, complete: true},
		{name: "incomplete inventory preserves unseen PR", run: observation.WorkflowRun{ID: 50, Event: "pull_request", HeadSHA: "closed"}, wantIDs: []int64{50}},
		{name: "non PR run", run: observation.WorkflowRun{ID: 50, Role: "update", Event: "schedule"}, complete: true, wantIDs: []int64{50}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var ids []int64
			for _, run := range runsForOpenPullRequests([]observation.WorkflowRun{test.run}, pullRequests, test.complete) {
				ids = append(ids, run.ID)
			}

			if !slices.Equal(ids, test.wantIDs) {
				t.Errorf("retained run IDs = %v, want %v", ids, test.wantIDs)
			}
		})
	}
}

func TestRunKind(t *testing.T) {
	for _, test := range []struct {
		name               string
		run                observation.WorkflowRun
		wantRole, wantKind string
	}{
		{name: "explicit role overrides inferred name", run: observation.WorkflowRun{Role: "update", Name: "Release"}, wantRole: "update", wantKind: "role:update"},
		{name: "release path", run: observation.WorkflowRun{Name: "Release SDK", Path: "sdk.yml"}, wantRole: "release-to-candidate", wantKind: "role:release-to-candidate:path:sdk.yml"},
		{name: "PR path", run: observation.WorkflowRun{Event: "pull_request", Path: "pr.yml"}, wantRole: "pull-request", wantKind: "role:pull-request:path:pr.yml"},
		{name: "unknown", run: observation.WorkflowRun{Name: "Unclassified", Path: "misc.yml"}, wantRole: "other", wantKind: "role:other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			role, kind := runKind(test.run)
			if role != test.wantRole {
				t.Errorf("role = %q, want %q", role, test.wantRole)
			}

			if kind != test.wantKind {
				t.Errorf("kind = %q, want %q", kind, test.wantKind)
			}
		})
	}
}
