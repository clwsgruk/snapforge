package databranch

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// RepairCovered reports whether another repair or an open repair PR already
// covers this repository and finding. Pass the pending claim's ID on replay
// and worker admission so it cannot block itself, or "" before reservation.
func (d Dashboard) RepairCovered(subject operation.Subject, claimID string) bool {
	for _, op := range d.Operations {
		if op.Subject.Repository != subject.Repository || op.Subject.FindingID != subject.FindingID || (claimID != "" && op.ID == claimID) {
			continue
		}

		if op.repairInFlight() {
			return true
		}

		if pr, ok := op.ConfirmedPullRequest(); ok && d.repairPullOpen(pr) {
			return true
		}
	}

	for _, action := range d.PendingActions {
		if action.Kind != "proposal-approval" || action.Review == nil ||
			action.Repository != subject.Repository || action.FindingID != subject.FindingID {
			continue
		}

		if d.proposalInFlight(action) {
			return true
		}
	}

	return false
}

// AwaitingStaging reports a validated repair with no recorded staging step.
// A caller acting on a claim must also check its owner.
func (o Operation) AwaitingStaging() bool {
	return o.Kind == operation.KindRepair && o.Outcome == operation.OutcomeValidated &&
		!slices.ContainsFunc(o.Phases, func(phase Phase) bool { return phase.Step == "staging" })
}

func (o Operation) repairInFlight() bool {
	switch o.Kind {
	case operation.KindRepair:
		return !o.Status.Terminal() || o.Owner != nil && o.AwaitingStaging()
	case operation.KindApply:
		return o.Intent != nil && o.Intent.Action == operation.ActionApprove && (!o.Status.Terminal() || o.ApplyNeedsReconciliation())
	default:
		return false
	}
}

func (d Dashboard) proposalInFlight(action PendingAction) bool {
	switch action.State {
	case ActionPending, ActionSubmitted, ActionApproved:
		if !action.EvidenceStale && (action.ExpiresAt.IsZero() || d.GeneratedAt.Before(action.ExpiresAt)) {
			return true
		}
	}

	// A maintainer can open the exact staged change outside Snapforge.
	review := action.Review

	return review.StagingCommitSHA != "" && review.StagingBranch != "" && slices.ContainsFunc(d.Observations.PullRequests, func(pr observation.PullRequest) bool {
		return pr.Repository == action.Repository && pr.HeadSHA == review.StagingCommitSHA && pr.Head == review.StagingBranch
	})
}

// ConfirmedPullRequest returns the exact PR opened or reconciled by this
// successful approval. An approval decision alone is insufficient.
func (o Operation) ConfirmedPullRequest() (operation.EffectReceipt, bool) {
	if o.Kind != operation.KindApply || o.Intent == nil || o.Intent.Action != operation.ActionApprove ||
		o.Status != operation.StatusSucceeded || (o.Outcome != operation.OutcomeCompleted && o.Outcome != operation.OutcomeAlreadyApplied) {
		return operation.EffectReceipt{}, false
	}

	var latest operation.EffectReceipt
	for _, receipt := range o.Receipts {
		if receipt.Effect == operation.EffectPullRequest && receipt.Repository == o.Subject.Repository &&
			receipt.Validate() == nil && receipt.RecordedAt.After(latest.RecordedAt) {
			latest = receipt
		}
	}

	return latest, latest.URL != ""
}

// AwaitingObservation reports whether no repository scan has yet caught up
// with a confirmed effect. An unrelated repository's scan cannot supersede it.
func (d Dashboard) AwaitingObservation(receipt operation.EffectReceipt) bool {
	return !slices.ContainsFunc(d.Coverage, func(entry RepositoryCoverage) bool {
		return entry.Repository == receipt.Repository && !entry.CollectedAt.Before(receipt.RecordedAt)
	})
}

func (d Dashboard) repairPullOpen(receipt operation.EffectReceipt) bool {
	return d.AwaitingObservation(receipt) || slices.ContainsFunc(d.Observations.PullRequests, func(pr observation.PullRequest) bool {
		return pr.Repository == receipt.Repository && pr.Number == receipt.Number
	})
}
