package databranch

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepairPRCoverageFollowsTheRepositoryScan(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers(1, 999999))
		at := time.Unix(1700000000, 0).UTC()
		subject := operation.Subject{Repository: "org/app", FindingID: "finding-defect"}
		receipt := operation.EffectReceipt{
			Effect: operation.EffectPullRequest, Repository: subject.Repository, Number: number, RecordedAt: at,
			URL: fmt.Sprintf("https://github.com/org/app/pull/%d", number),
		}
		apply := Operation{
			ID: "op-apply-repair", Kind: operation.KindApply, Subject: subject, Status: operation.StatusSucceeded,
			Outcome: hegel.Draw(ht, hegel.SampledFrom([]operation.Outcome{operation.OutcomeCompleted, operation.OutcomeAlreadyApplied})),
			Intent:  &operation.Intent{Action: operation.ActionApprove}, Receipts: []operation.EffectReceipt{receipt},
		}
		apply.Subject.ProposalID = "proposal-a"
		apply.Subject.ActionID = "action-a"
		d := Dashboard{Operations: []Operation{apply}, Coverage: []RepositoryCoverage{
			{Repository: subject.Repository, CollectedAt: at.Add(-time.Nanosecond)},
			{Repository: "other/app", CollectedAt: at.Add(time.Minute)},
		}}
		d.Observations.PullRequests = []observation.PullRequest{{Repository: "other/app", Number: number}, {Repository: subject.Repository, Number: number + 1}}

		if !d.RepairCovered(subject, "") {
			ht.Fatal("receipt should prevent a second repair before the next scan")
		}

		d.Coverage[0].CollectedAt = at.Add(hegel.Draw(ht, hegel.Integers[time.Duration](0, time.Hour)))
		if d.RepairCovered(subject, "") {
			ht.Fatal("unrelated PR or historical receipt blocked a repair after closure")
		}

		d.Observations.PullRequests = append(d.Observations.PullRequests, observation.PullRequest{Repository: subject.Repository, Number: number})
		if !d.RepairCovered(subject, "") {
			ht.Fatal("the scanned open PR lost its finding")
		}

		d.Operations[0].Subject.FindingID = "finding-other"
		if d.RepairCovered(subject, "") {
			ht.Fatal("a different finding was blocked")
		}
	}, hegel.WithTestCases(1000))
}

func TestStagedRepairCoverage(t *testing.T) {
	const repo = "org/app"

	subject := operation.Subject{Repository: repo, FindingID: "finding-defect"}
	now := time.Unix(1700000000, 0).UTC()
	review := &ProposalReview{StagingBranch: "maintenance/finding-0123456789abcdef", StagingCommitSHA: strings.Repeat("a", 40)}

	d := Dashboard{GeneratedAt: now, PendingActions: []PendingAction{{
		Kind: "proposal-approval", Repository: repo, FindingID: subject.FindingID, Review: review,
		State: ActionPending, ExpiresAt: now.Add(time.Hour),
	}}}
	if !d.RepairCovered(subject, "") {
		t.Fatal("pending review lost the repair")
	}

	d.GeneratedAt = now.Add(time.Hour)
	if d.RepairCovered(subject, "") {
		t.Fatal("expired proposal blocked the repair")
	}

	d.Observations.PullRequests = []observation.PullRequest{{Repository: repo, Number: 42, Head: review.StagingBranch, HeadSHA: review.StagingCommitSHA}}
	if !d.RepairCovered(subject, "") {
		t.Fatal("PR for the exact staged change was ignored")
	}

	d.Observations.PullRequests[0].HeadSHA = strings.Repeat("b", 40)
	if d.RepairCovered(subject, "") {
		t.Fatal("a branch name alone blocked the repair")
	}
}

func TestRepairCoverageDuringStagingAndPRSubmission(t *testing.T) {
	subject := operation.Subject{Repository: "org/app", FindingID: "finding-defect"}
	stage := Operation{
		ID: "repair", Subject: subject, Kind: operation.KindRepair, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeValidated, Owner: &operation.ClaimOwner{},
	}

	d := Dashboard{Operations: []Operation{stage}}
	if !d.RepairCovered(subject, "") {
		t.Fatal("a validated candidate awaiting staging lost coverage")
	}

	d.Operations[0].Phases = []Phase{{Step: "staging", Status: PhaseFailure}}
	if d.RepairCovered(subject, "") {
		t.Fatal("a completed staging failure blocked the finding")
	}

	d.Operations = append(d.Operations, Operation{
		ID: "apply", Subject: subject, Kind: operation.KindApply, Intent: &operation.Intent{Action: operation.ActionApprove},
		Status: operation.StatusUnknown, Outcome: operation.OutcomeUnknown,
	})
	if !d.RepairCovered(subject, "") {
		t.Fatal("an unresolved PR write lost coverage before reconciliation")
	}

	d.Operations[1].Status, d.Operations[1].Outcome = operation.StatusSkipped, operation.OutcomePolicyRefused
	if d.RepairCovered(subject, "") {
		t.Fatal("an unsuccessful PR submission blocked the finding")
	}
}
