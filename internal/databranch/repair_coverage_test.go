package databranch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepairPRCoverageFollowsTheRepositoryScan(t *testing.T) {
	t.Parallel()

	at := time.Unix(1700000000, 0).UTC()

	subject := operation.Subject{Repository: "org/app", FindingID: "finding-defect"}
	for _, outcome := range []operation.Outcome{operation.OutcomeCompleted, operation.OutcomeAlreadyApplied} {
		apply := Operation{
			ID: "op-apply-repair", Kind: operation.KindApply, Subject: subject, Status: operation.StatusSucceeded,
			Outcome: outcome, Intent: &operation.Intent{Action: operation.ActionApprove}, Receipts: []operation.EffectReceipt{pullReceipt(subject.Repository, 42, at)},
		}
		apply.Subject.ProposalID = "proposal-a"
		apply.Subject.ActionID = "action-a"

		d := Dashboard{Operations: []Operation{apply}, Coverage: []RepositoryCoverage{
			{Repository: subject.Repository}, {Repository: "other/app", CollectedAt: at.Add(time.Minute)},
		}}
		for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
			d.Coverage[0].CollectedAt = at.Add(delta)

			d.Observations.PullRequests = []observation.PullRequest{{Repository: "other/app", Number: 42}, {Repository: subject.Repository, Number: 43}}
			if covered := d.RepairCovered(subject, ""); covered != (delta < 0) {
				t.Fatalf("%s, scan offset %v, no matching PR: covered=%t", outcome, delta, covered)
			}

			d.Observations.PullRequests = append(d.Observations.PullRequests, observation.PullRequest{Repository: subject.Repository, Number: 42})
			if !d.RepairCovered(subject, "") || d.RepairCovered(subject, apply.ID) || d.RepairCovered(operation.Subject{Repository: subject.Repository, FindingID: "finding-other"}, "") {
				t.Fatalf("%s, scan offset %v: open PR failed to cover only its own finding or blocked itself", outcome, delta)
			}
		}
	}
}

func pullReceipt(repo string, number int, at time.Time) operation.EffectReceipt {
	return operation.EffectReceipt{
		Effect: operation.EffectPullRequest, Repository: repo, Number: number, RecordedAt: at,
		URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, number),
	}
}

func TestConfirmedPullRequestSelectsLatestMatchingReceipt(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers(1, 999999))
		at := time.Unix(1700000000, 0).UTC()
		delta := hegel.Draw(ht, hegel.Integers[time.Duration](1, time.Hour))
		want := pullReceipt("org/app", number, at)
		receipts := []operation.EffectReceipt{
			pullReceipt("org/app", number+1, at.Add(-delta)),
			pullReceipt("other/app", number, at.Add(delta)),
		}
		i := hegel.Draw(ht, hegel.Integers(0, len(receipts)))

		apply := Operation{
			Kind: operation.KindApply, Subject: operation.Subject{Repository: want.Repository}, Status: operation.StatusSucceeded,
			Outcome: operation.OutcomeCompleted, Intent: &operation.Intent{Action: operation.ActionApprove}, Receipts: slices.Insert(receipts, i, want),
		}
		if got, ok := apply.ConfirmedPullRequest(); !ok || got != want {
			ht.Fatalf("confirmed PR = %+v, %t, want %+v", got, ok, want)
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

	d.Operations[0].Owner = nil
	if !d.Operations[0].AwaitingStaging() || d.RepairCovered(subject, "") {
		t.Fatal("an unowned historical validation must not block a fresh repair")
	}

	d.Operations[0].Owner = stage.Owner
	for _, phase := range []Phase{
		{Step: "staging", Status: PhaseFailure},
		{Step: "staging", Status: PhaseSuccess},
		{Step: "staging", Name: "Staging outcome unconfirmed", Status: PhaseFailure},
	} {
		d.Operations[0].Phases = []Phase{phase}
		if d.Operations[0].AwaitingStaging() || d.RepairCovered(subject, "") {
			t.Fatalf("recorded staging step blocked the finding: %+v", phase)
		}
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
