package dashboard

import (
	"fmt"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func repairPullRevision(number int) databranch.Revision {
	const repo = "snapcrafters/flightgear"

	at := time.Date(2026, time.December, 14, 16, 0, 47, 0, time.UTC)
	repair := databranch.Operation{
		Kind: operation.KindRepair, ID: "repair-1", Subject: operation.Subject{Repository: repo, FindingID: "finding-1"},
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeValidated,
	}
	other := repair
	other.ID = "repair-2"
	apply := databranch.Operation{
		Kind: operation.KindApply, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		Subject: operation.Subject{Repository: repo, FindingID: "finding-1", ActionID: "action-1", ProposalID: "proposal-1"},
		Intent:  &operation.Intent{Action: operation.ActionApprove, SubjectID: "action-1"},
		Lineage: operation.Lineage{ParentOperationID: repair.ID},
		Receipts: []operation.EffectReceipt{{
			Repository: repo, Effect: operation.EffectPullRequest, RecordedAt: at,
			Number: number, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, number),
		}},
	}

	return databranch.Revision{Trusted: true, Dashboard: databranch.Dashboard{
		Operations: []databranch.Operation{repair, other, apply},
		Coverage:   []databranch.RepositoryCoverage{{Repository: repo, CollectedAt: at.Add(-time.Minute)}},
		PendingActions: []databranch.PendingAction{{
			ID: "action-1", Kind: "proposal-approval", Repository: repo, OperationID: repair.ID,
			FindingID: "finding-1", ProposalID: "proposal-1", State: databranch.ActionAcknowledged, Summary: "fix: drop stale patch",
		}},
	}}
}

func TestConfirmedRepairAppearsOnceUntilRepositoryScan(t *testing.T) {
	source := NewSource(nil, SourceOptions{})

	rev := repairPullRevision(22)
	pr := rev.Dashboard.Operations[2].Receipts[0]

	view := source.view(rev)
	if len(view.PullRequests) != 1 || view.PullRequests[0].URL != pr.URL || view.PullRequests[0].Title != "fix: drop stale patch" ||
		view.Operations[0].PullRequestURL != pr.URL || view.Operations[1].PullRequestURL != "" || len(rev.Dashboard.Observations.PullRequests) != 0 {
		t.Fatalf("receipt did not move the exact repair: %+v, %+v", view.PullRequests, view.Operations)
	}

	rev.Dashboard.Observations.PullRequests = []observation.PullRequest{{Repository: pr.Repository, Number: pr.Number, URL: pr.URL, Title: "Edited title"}}
	if got := source.view(rev).PullRequests; len(got) != 1 || got[0].Title != "Edited title" {
		t.Fatalf("duplicate or overwritten PR: %+v", got)
	}

	rev.Dashboard.Observations.PullRequests = nil
	rev.Dashboard.Coverage = []databranch.RepositoryCoverage{{
		Repository: pr.Repository, CollectedAt: pr.RecordedAt,
	}}

	view = source.view(rev)
	if len(view.PullRequests) != 0 || view.Operations[0].PullRequestURL != pr.URL {
		t.Fatal("new scan must retire the PR row without reviving the repair")
	}
}

func TestUnconfirmedPRDoesNotRetireRepair(t *testing.T) {
	source := NewSource(nil, SourceOptions{})

	for _, mutate := range []func(*databranch.Operation){
		func(op *databranch.Operation) { op.Receipts = nil },
		func(op *databranch.Operation) { op.Receipts[0].Number++ },
		func(op *databranch.Operation) { op.Receipts[0].Effect = operation.EffectComment },
		func(op *databranch.Operation) { op.Subject.Repository = "other/repo" },
		func(op *databranch.Operation) { op.Outcome = operation.OutcomePolicyRefused },
		func(op *databranch.Operation) { op.Status = operation.StatusFailed },
		func(op *databranch.Operation) { op.Intent.Action = operation.ActionNotify },
		func(op *databranch.Operation) { op.Lineage.ParentOperationID = "" },
	} {
		rev := repairPullRevision(22)
		mutate(&rev.Dashboard.Operations[2])

		view := source.view(rev)
		if view.Operations[0].PullRequestURL != "" || len(view.PullRequests) != 0 {
			t.Fatalf("unconfirmed PR replaced the repair: %+v", rev.Dashboard.Operations[2])
		}
	}

	rev := repairPullRevision(22)
	rev.Trusted = false

	view := source.view(rev)
	if view.Operations[0].PullRequestURL != "" || len(view.PullRequests) != 0 {
		t.Fatal("untrusted receipt affected the overview")
	}
}
