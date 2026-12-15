package databranch

import (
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

	id, requestID := reservation.Subject.AutomaticEffectIDs(intent.Action, reservation.RequestID)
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
		binding := CurrentRerunBinding(d, finding)

		return binding != nil && action.Effect.Run != nil && *action.Effect.Run == *binding.Run &&
			action.Effect.HeadSHA == binding.HeadSHA && action.Effect.TimeoutConclusion == binding.TimeoutConclusion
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

// CurrentRerunBinding identifies the exact attempt authorized by the current transient verdict.
// A cancelled or timed-out attempt also requires a timeout diagnosis bound to its attempt URL.
func CurrentRerunBinding(d Dashboard, finding observation.Finding) *EffectBinding {
	verdict, ok := currentScannedClassification(finding, d.Classifications)
	if !ok || finding.SourceURL == "" || verdict.Disposition != observation.Transient || (verdict.SourceURL != "" && verdict.SourceURL != finding.SourceURL) {
		return nil
	}

	// Earlier scans authorized Pages state review as an ordinary rerun.
	// A historical consensus hides its component diagnoses. Unless the
	// timeout flag disambiguates it, require a current-policy assessment.
	if verdict.ClassifierID == "github-pages-state" || (verdict.ClassifierID == "job-consensus" && !verdict.GitHubJobTimeout &&
		verdict.ID != operation.AssessmentID(finding.ID, finding.ObservationRef, operation.ClassificationPolicyRevision, verdict.ClassifierID)) {
		return nil
	}

	for _, run := range d.Observations.FailedRuns {
		if run.Repository != finding.Repository || !operation.ValidRepository(run.Repository) || run.ID <= 0 || run.Attempt < 1 ||
			run.AttemptURL() != finding.SourceURL || !effectHeadSHA.MatchString(run.HeadSHA) || run.Status != "completed" {
			continue
		}

		binding := &EffectBinding{
			Run: &operation.EffectTargetRun{Repository: run.Repository, ID: run.ID, Attempt: run.Attempt}, HeadSHA: run.HeadSHA,
		}
		if run.Conclusion == "failure" {
			return binding
		}

		if (run.Conclusion == "cancelled" || run.Conclusion == "timed_out") && verdict.GitHubJobTimeout && verdict.SourceURL == finding.SourceURL {
			binding.TimeoutConclusion = run.Conclusion

			return binding
		}
	}

	return nil
}
