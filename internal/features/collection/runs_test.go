package collection

import (
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

func TestInProgressRunDoesNotHideCompletedFailure(t *testing.T) {
	runs := []snapshot.WorkflowRun{
		{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "failure", CreatedAt: "2026-06-01T10:00:00Z"},
		{Repository: "snapcrafters/example", ID: 11, Name: "Release", Status: "in_progress", CreatedAt: "2026-06-01T11:00:00Z"},
	}

	failed := latestFailingRunsByKind(runs)
	active := latestInProgressRunsByKind(runs)
	if len(failed) != 1 || failed[0].ID != 10 {
		t.Fatalf("expected outstanding run 10, got %#v", failed)
	}
	if len(active) != 1 || active[0].ID != 11 {
		t.Fatalf("expected active run 11, got %#v", active)
	}
}

func TestNewerInProgressRunSupersedesCancellation(t *testing.T) {
	runs := []snapshot.WorkflowRun{
		{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-06-01T10:00:00Z"},
		{Repository: "snapcrafters/example", ID: 11, Name: "Release", Status: "in_progress", CreatedAt: "2026-06-01T11:00:00Z"},
	}

	if failed := latestFailingRunsByKind(runs); len(failed) != 0 {
		t.Fatalf("superseded cancellation should not remain failed, got %#v", failed)
	}
	active := latestInProgressRunsByKind(runs)
	if len(active) != 1 || active[0].ID != 11 {
		t.Fatalf("expected superseding active run 11, got %#v", active)
	}
}

func TestCancellationWithoutNewerActiveRunRemainsFailed(t *testing.T) {
	runs := []snapshot.WorkflowRun{
		{Repository: "snapcrafters/example", ID: 10, Name: "Release", Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-06-01T10:00:00Z"},
	}

	failed := latestFailingRunsByKind(runs)
	if len(failed) != 1 || failed[0].ID != 10 {
		t.Fatalf("expected cancellation 10 to remain failed, got %#v", failed)
	}
}

func TestNewerCompletedSuccessResolvesFailureByCreatedTime(t *testing.T) {
	runs := []snapshot.WorkflowRun{
		{Repository: "snapcrafters/example", ID: 10, Name: "Update", Conclusion: "failure", CreatedAt: "2026-06-01T10:00:00Z", UpdatedAt: "2026-06-01T13:00:00Z"},
		{Repository: "snapcrafters/example", ID: 11, Name: "Update", Conclusion: "success", CreatedAt: "2026-06-01T11:00:00Z", UpdatedAt: "2026-06-01T11:05:00Z"},
	}
	if failed := latestFailingRunsByKind(runs); len(failed) != 0 {
		t.Fatalf("newer success should resolve the failure, got %#v", failed)
	}
}

func TestReleaseWorkflowPathsRemainDistinct(t *testing.T) {
	runs := []snapshot.WorkflowRun{
		{Repository: "snapcrafters/example", ID: 30, Name: "Release content", Path: ".github/workflows/release-content.yml", Conclusion: "success", CreatedAt: "2026-06-01T12:05:00Z"},
		{Repository: "snapcrafters/example", ID: 40, Name: "Release SDK", Path: ".github/workflows/release-sdk.yml", Conclusion: "failure", CreatedAt: "2026-06-01T12:00:00Z"},
	}
	failed := latestFailingRunsByKind(runs)
	if len(failed) != 1 || failed[0].ID != 40 {
		t.Fatalf("expected SDK failure to remain, got %#v", failed)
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
	workflows := []snapshot.Workflow{
		{Repository: "snapcrafters/example", Path: ".github/workflows/release-to-candidate.yaml", Name: "Release", State: "active"},
		{Repository: "snapcrafters/example-sdk", Path: ".github/workflows/release-sdk.yml", Name: "Release SDK", State: "active"},
	}
	drift := workflowFilenameDrift(workflows)
	if len(drift) != 1 || drift[0].ExpectedPath != ".github/workflows/release-to-candidate.yml" {
		t.Fatalf("unexpected drift: %#v", drift)
	}
}

func TestPullRequestRunMatchesOpenPullRequestHeadSHA(t *testing.T) {
	runs := []snapshot.WorkflowRun{{Repository: "snapcrafters/example", ID: 50, Name: "PR", Event: "pull_request", HeadSHA: "abc123"}}
	pullRequests := []snapshot.PullRequest{{Repository: "snapcrafters/example", Number: 7, HeadSHA: "abc123"}}
	current := runsForOpenPullRequests(runs, pullRequests, true)
	if len(current) != 1 || current[0].ID != 50 {
		t.Fatalf("expected head-SHA match, got %#v", current)
	}
}
