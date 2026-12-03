package ledger

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMonitorPlanLeavesYoungNoticesAvailableForLaterScans(t *testing.T) {
	t.Parallel()

	repository := "snapcrafters/example"
	now := testPublishTime
	young := now.Add(-operation.FYICooldown + time.Second).Format(time.RFC3339)
	due := now.Add(-operation.FYICooldown).Format(time.RFC3339)

	dashboard := EmptyDashboard("test", now)
	dashboard.Observations.TestingIssues = []observation.Issue{{Repository: repository, Number: 42, CreatedAt: young}}
	dashboard.Observations.PullRequests = []observation.PullRequest{{Repository: repository, Number: 43, CreatedAt: due}}
	action := databranch.PendingAction{
		Repository: repository, Kind: string(operation.ActionNotify),
		Effect: &databranch.EffectBinding{IssueKind: "issue", IssueNumber: 42},
	}

	if noticeDue(dashboard, action, now) || !noticeDue(dashboard, action, now.Add(time.Second)) {
		t.Fatal("issue eligibility did not wait for the creation-time cooldown")
	}

	action.Effect.IssueKind, action.Effect.IssueNumber = "pull-request", 43
	if !noticeDue(dashboard, action, now) {
		t.Fatal("pull request should become eligible when the cooldown ends")
	}
}
