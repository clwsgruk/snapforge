package dashboard

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func rerunRevision() databranch.Revision {
	const repo = "snapcrafters/example"

	observed := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	run := observation.WorkflowRun{Repository: repo, ID: 42, Attempt: 1, Status: "completed", Conclusion: "failure"}
	receipt := operation.EffectReceipt{
		Effect: operation.EffectRerun, Repository: repo, URL: run.AttemptURL(), RecordedAt: observed.Add(time.Minute),
		TargetRun: &operation.EffectTargetRun{Repository: repo, ID: 42, Attempt: 1},
	}

	return databranch.Revision{Trusted: true, Dashboard: databranch.Dashboard{
		Coverage:     []databranch.RepositoryCoverage{{Repository: repo, CollectedAt: observed}},
		Observations: databranch.Snapshot{FailedRuns: []observation.WorkflowRun{run}},
		Findings:     []observation.Finding{{Kind: "failed-run", Repository: repo, SourceURL: run.AttemptURL(), Status: observation.FindingOpen}},
		Operations: []databranch.Operation{{
			Kind: operation.KindApply, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
			Subject: operation.Subject{Repository: repo}, Intent: &operation.Intent{Action: operation.ActionRerun},
			Receipts: []operation.EffectReceipt{receipt},
		}},
	}}
}

func TestRequestedRerunMovesOnlyTheBoundFailure(t *testing.T) {
	rev := rerunRevision()
	op := &rev.Dashboard.Operations[0]
	op.Outcome = operation.OutcomeAlreadyApplied
	receipt := op.Receipts[0]
	// A missed repository retains its previous collection time when others are scanned.
	rev.Dashboard.Coverage[0].Stale = true
	rev.Dashboard.Coverage = append(rev.Dashboard.Coverage, databranch.RepositoryCoverage{
		Repository: "other/repo", CollectedAt: receipt.RecordedAt.Add(time.Hour),
	})
	other := observation.WorkflowRun{Repository: "other/repo", ID: 42, Attempt: 1, Status: "completed", Conclusion: "failure"}
	rev.Dashboard.Observations.FailedRuns = append(rev.Dashboard.Observations.FailedRuns, other)
	rev.Dashboard.Findings = append(rev.Dashboard.Findings, observation.Finding{
		Kind: "failed-run", Repository: other.Repository, SourceURL: other.AttemptURL(), Status: observation.FindingOpen,
	})
	source := NewSource(nil, SourceOptions{})

	view := source.view(rev)
	if len(view.RequestedReruns) != 1 || view.RequestedReruns[0].AttemptURL() != receipt.URL ||
		!view.RequestedReruns[0].RerunRequestedAt.Equal(receipt.RecordedAt) || len(view.InProgressRuns) != 0 ||
		len(view.FailedRuns) != 1 || view.FailedRuns[0].AttemptURL() != other.AttemptURL() ||
		view.Summary.FailedCount != 1 || view.Summary.InProgressCount != 1 || view.Summary.Health != "attention" {
		t.Fatalf("projected runs = %+v, failures = %+v, summary = %+v", view.RequestedReruns, view.FailedRuns, view.Summary)
	}

	if len(rev.Dashboard.Observations.FailedRuns) != 2 || rev.Dashboard.Findings[0].Status != observation.FindingOpen {
		t.Fatal("view mutated the signed observation or finding")
	}
}

func TestRequestedRerunRequiresNewerSuccessfulReceipt(t *testing.T) {
	tests := map[string]func(*databranch.Revision){
		"credential skip": func(r *databranch.Revision) {
			r.Dashboard.Operations[0].Outcome = operation.OutcomeSkippedNoWriteCredential
		},
		"unsuccessful apply":      func(r *databranch.Revision) { r.Dashboard.Operations[0].Status = operation.StatusFailed },
		"missing receipt":         func(r *databranch.Revision) { r.Dashboard.Operations[0].Receipts = nil },
		"other run":               func(r *databranch.Revision) { r.Dashboard.Observations.FailedRuns[0].ID++ },
		"other attempt":           func(r *databranch.Revision) { r.Dashboard.Observations.FailedRuns[0].Attempt++ },
		"cancel receipt":          func(r *databranch.Revision) { r.Dashboard.Operations[0].Receipts[0].Effect = operation.EffectCancel },
		"untrusted":               func(r *databranch.Revision) { r.Trusted = false },
		"unknown collection time": func(r *databranch.Revision) { r.Dashboard.Coverage = nil },
		"equal collection time": func(r *databranch.Revision) {
			r.Dashboard.Coverage[0].CollectedAt = r.Dashboard.Operations[0].Receipts[0].RecordedAt
		},
		"later collection": func(r *databranch.Revision) {
			r.Dashboard.Coverage[0].CollectedAt = r.Dashboard.Coverage[0].CollectedAt.Add(time.Hour)
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			rev := rerunRevision()
			change(&rev)

			view := NewSource(nil, SourceOptions{}).view(rev)
			if len(view.RequestedReruns) != 0 || len(view.FailedRuns) != 1 ||
				view.Summary.FailedCount != 1 || view.Summary.InProgressCount != 0 {
				t.Fatalf("requested = %+v, failures = %+v, summary = %+v", view.RequestedReruns, view.FailedRuns, view.Summary)
			}
		})
	}
}

func TestObservedActiveAttemptSupersedesRequestedRerun(t *testing.T) {
	rev := rerunRevision()
	run := rev.Dashboard.Observations.FailedRuns[0]
	run.Attempt, run.Status, run.Conclusion = 2, "queued", ""
	rev.Dashboard.Observations.InProgressRuns = []observation.WorkflowRun{run}

	view := NewSource(nil, SourceOptions{}).view(rev)
	if len(view.RequestedReruns) != 0 || len(view.InProgressRuns) != 1 || view.InProgressRuns[0].Attempt != 2 ||
		view.Summary.InProgressCount != 1 || view.Summary.FailedCount != 0 || view.Summary.Health != "healthy" {
		t.Fatalf("requested = %+v, active = %+v, summary = %+v", view.RequestedReruns, view.InProgressRuns, view.Summary)
	}
}

func TestOperationHistoryShowsConfirmedRerunRequests(t *testing.T) {
	for _, outcome := range []operation.Outcome{operation.OutcomeCompleted, operation.OutcomeAlreadyApplied} {
		rev := rerunRevision()
		op := &rev.Dashboard.Operations[0]
		op.ID, op.Outcome = "op-rerun", outcome
		// The history outlives the activity row when a later scan sees the result.
		rev.Dashboard.Observations.FailedRuns = nil
		source := NewSource(nil, SourceOptions{})

		if got := source.view(rev).Operations[0].Label; got != "Rerun requested" {
			t.Errorf("confirmed %s rerun label = %q", outcome, got)
		}

		rev.Trusted = false
		if got := source.view(rev).Operations[0].Label; got == "Rerun requested" {
			t.Error("untrusted receipt confirmed a rerun")
		}

		rev.Trusted = true
		op.Receipts = nil

		if got := source.view(rev).Operations[0].Label; got == "Rerun requested" {
			t.Error("a rerun intent without a receipt confirmed a rerun")
		}
	}
}
