package databranch

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// AutomaticEffectFor matches a scan's durable reservation to its exact action.
// Read-only reconciliation can still inspect a previously reserved target
// after newer observations invalidate the action.
func AutomaticEffectFor(d Dashboard, reservation Operation, reconcile bool) (PendingAction, bool) {
	intent := reservation.Intent
	if intent == nil || !operation.AutomaticEffectAction(intent.Action) || reservation.Kind != operation.KindApply {
		return PendingAction{}, false
	}

	id, requestID := operation.AutomaticEffectIDs(reservation.Subject.Repository, reservation.Subject.FindingID)
	if id != reservation.ID || requestID != reservation.RequestID {
		return PendingAction{}, false
	}

	for _, action := range d.PendingActions {
		if action.ID != intent.SubjectID || action.ID != reservation.Subject.ActionID || action.Kind != string(intent.Action) ||
			action.Repository != reservation.Subject.Repository || action.FindingID != reservation.Subject.FindingID ||
			action.ProposalID != "" || action.RequestID != requestID || action.BindingHash != intent.ExpectedBinding ||
			action.OperationID != reservation.Lineage.ParentOperationID || action.Effect == nil {
			continue
		}

		if reconcile {
			return action, action.State == ActionSubmitted || action.State == ActionInvalidated
		}

		return action, action.State == ActionSubmitted && AutomaticEffectCurrent(d, action)
	}

	return PendingAction{}, false
}

// AutomaticEffectCurrent requires the current monitor coverage and finding to
// identify the same eligible effect.
func AutomaticEffectCurrent(d Dashboard, action PendingAction) bool {
	if d.LastScan == nil || action.Effect == nil || action.EvidenceStale || action.FindingID == "" {
		return false
	}

	for _, finding := range d.Findings {
		if finding.Repository == action.Repository && finding.ID == action.FindingID && finding.Status == observation.FindingOpen &&
			HasCurrentRepairCoverage(d.LastScan, d.Coverage, finding) {
			return automaticFindingMatches(d, finding, action)
		}
	}

	return false
}

func automaticFindingMatches(d Dashboard, finding observation.Finding, action PendingAction) bool {
	switch operation.Action(action.Kind) {
	case operation.ActionEnable:
		for _, workflow := range d.Observations.DisabledWorkflows {
			if finding.Fingerprint != "" && workflow.ID == action.Effect.WorkflowID && workflow.Repository == finding.Repository &&
				workflow.InactivityFingerprint() == finding.Fingerprint && workflow.URL != "" && workflow.URL == action.Effect.WorkflowURL &&
				finding.Kind == observation.WorkflowInactivity && finding.SourceURL == workflow.URL {
				return true
			}
		}
	case operation.ActionRerun:
		classification, current := currentScannedClassification(finding, d.Classifications)
		if !current || classification.Disposition != observation.Transient || action.Effect.Run == nil || action.Effect.Run.Attempt != 1 {
			return false
		}

		run := action.Effect.Run
		for _, observed := range d.Observations.FailedRuns {
			if observed.Repository == run.Repository && observed.ID == run.ID && observed.Attempt == run.Attempt &&
				observed.HeadSHA == action.Effect.HeadSHA && finding.SourceURL == fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", run.Repository, run.ID, run.Attempt) {
				return true
			}
		}
	case operation.ActionNotify:
		if action.Effect.IssueNumber <= 0 {
			return false
		}

		if action.Effect.IssueKind == "issue" && finding.Kind == "testing-issue" {
			for _, item := range d.Observations.TestingIssues {
				if item.FYIEligible && item.Repository == action.Repository && item.Number == action.Effect.IssueNumber && item.URL == finding.SourceURL && item.URL != "" {
					return true
				}
			}
		}

		if action.Effect.IssueKind == "pull-request" && finding.Kind == "pull-request" {
			for _, item := range d.Observations.PullRequests {
				if item.FYIEligible && item.Repository == action.Repository && item.Number == action.Effect.IssueNumber && item.URL == finding.SourceURL && item.URL != "" {
					return true
				}
			}
		}
	}

	return false
}
