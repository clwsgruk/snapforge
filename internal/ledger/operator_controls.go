package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const scanActionPrefix = "action-scan-"

func (r *reduction) projectScanActions() {
	dashboard := &r.state.Dashboard
	if dashboard.LastScan == nil {
		return
	}

	candidates := make(map[string]snapshot.PendingAction)
	classifications := latestAuthoritative(dashboard.Classifications)

	for _, finding := range dashboard.Findings {
		if finding.Status != observation.FindingOpen {
			continue
		}

		var candidate snapshot.PendingAction

		switch {
		case finding.Kind == observation.WorkflowInactivity && dashboard.LastScan.Run.Workflow == "monitor.yaml":
			candidate = enableAction(dashboard, finding)
		case finding.Kind == "failed-run" && classifications[finding.ID].Disposition == observation.Transient:
			candidate = rerunAction(dashboard, finding)
		case finding.Kind == "testing-issue" || finding.Kind == "pull-request":
			candidate = notifyAction(dashboard, finding)
		}

		if candidate.ID != "" {
			candidates[candidate.ID] = candidate
		}
	}

	for _, run := range dashboard.Observations.InProgressRuns {
		if binding := runEffect(run); binding != nil {
			action := scanAction(dashboard.LastScan.OperationID, run.Repository, "", operation.ActionCancel, "Cancel workflow run", run.Name, binding, r.now)
			candidates[action.ID] = action
		}
	}

	for index, action := range dashboard.PendingActions {
		if !strings.HasPrefix(action.ID, scanActionPrefix) {
			continue
		}

		if _, observed := candidates[action.ID]; observed {
			if r.canRestoreFYI(action) {
				dashboard.PendingActions[index].State = snapshot.ActionPending
			}

			delete(candidates, action.ID)

			continue
		}

		if action.State == snapshot.ActionPending || action.State == snapshot.ActionApproved ||
			(action.State == snapshot.ActionSubmitted && operation.AutomaticEffectAction(operation.Action(action.Kind))) {
			dashboard.PendingActions[index].State = snapshot.ActionInvalidated
		}
	}

	for _, action := range candidates {
		dashboard.PendingActions = append(dashboard.PendingActions, action)
	}

	slices.SortFunc(dashboard.PendingActions, func(left, right snapshot.PendingAction) int { return strings.Compare(left.ID, right.ID) })
}

// A temporary gap in participation data can hide an otherwise pending FYI.
// Only restore it when an earlier request is known to have made no write.
func (r *reduction) canRestoreFYI(action snapshot.PendingAction) bool {
	if action.Kind != string(operation.ActionNotify) || action.State != snapshot.ActionInvalidated {
		return false
	}

	if action.RequestID == "" {
		return true
	}

	for _, op := range r.state.Dashboard.Operations {
		if op.Kind == operation.KindApply && op.RequestID == action.RequestID && op.Subject.ActionID == action.ID {
			return op.Outcome == operation.OutcomeSkippedNoWriteCredential || op.Outcome == operation.OutcomeStaleBinding || op.Outcome == operation.OutcomeExpired
		}
	}

	return false
}

func latestAuthoritative(classifications []observation.Classification) map[string]observation.Classification {
	latest := make(map[string]observation.Classification)
	withAgent := make(map[string]bool)

	for _, item := range classifications {
		if item.ClassifierID == operation.ClassifierAgentID {
			withAgent[item.FindingID] = true
		}
	}

	for _, item := range classifications {
		previous := latest[item.FindingID]
		if item.Revision > previous.Revision || previous.ID == "" ||
			(withAgent[item.FindingID] && item.Revision == previous.Revision && item.CreatedAt.After(previous.CreatedAt)) {
			latest[item.FindingID] = item
		}
	}

	for id, item := range latest {
		if !item.Authoritative {
			delete(latest, id)
		}
	}

	return latest
}

func enableAction(dashboard *snapshot.Dashboard, finding observation.Finding) snapshot.PendingAction {
	for _, workflow := range dashboard.Observations.DisabledWorkflows {
		if finding.Fingerprint != "" && workflow.Repository == finding.Repository && workflow.URL != "" && workflow.URL == finding.SourceURL &&
			workflow.InactivityFingerprint() == finding.Fingerprint {
			return scanAction(dashboard.LastScan.OperationID, finding.Repository, finding.ID, operation.ActionEnable,
				"Re-enable inactive workflow", finding.Summary, &snapshot.EffectBinding{WorkflowID: workflow.ID, WorkflowURL: workflow.URL}, finding.FirstSeenAt)
		}
	}

	return snapshot.PendingAction{}
}

func rerunAction(dashboard *snapshot.Dashboard, finding observation.Finding) snapshot.PendingAction {
	for _, run := range dashboard.Observations.FailedRuns {
		if run.Repository != finding.Repository || run.Attempt != 1 ||
			finding.SourceURL != fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", run.Repository, run.ID, run.Attempt) {
			continue
		}

		if binding := runEffect(run); binding != nil {
			return scanAction(dashboard.LastScan.OperationID, finding.Repository, finding.ID, operation.ActionRerun,
				"Rerun the failed workflow", finding.Summary, binding, finding.FirstSeenAt)
		}
	}

	return snapshot.PendingAction{}
}

func notifyAction(dashboard *snapshot.Dashboard, finding observation.Finding) snapshot.PendingAction {
	if !snapshot.HasCurrentRepairCoverage(dashboard.LastScan, dashboard.Coverage, finding) {
		return snapshot.PendingAction{}
	}

	for _, issue := range dashboard.Observations.TestingIssues {
		if finding.Kind == "testing-issue" && issue.FYIEligible && issue.Repository == finding.Repository && issue.URL != "" && issue.URL == finding.SourceURL && issue.Number > 0 {
			return scanAction(dashboard.LastScan.OperationID, finding.Repository, finding.ID, operation.ActionNotify,
				"Notify the operator", finding.Summary, &snapshot.EffectBinding{IssueNumber: issue.Number, IssueKind: "issue"}, finding.FirstSeenAt)
		}
	}

	for _, pull := range dashboard.Observations.PullRequests {
		if finding.Kind == "pull-request" && pull.FYIEligible && pull.Repository == finding.Repository && pull.URL != "" && pull.URL == finding.SourceURL && pull.Number > 0 {
			return scanAction(dashboard.LastScan.OperationID, finding.Repository, finding.ID, operation.ActionNotify,
				"Notify the operator", finding.Summary, &snapshot.EffectBinding{IssueNumber: pull.Number, IssueKind: "pull-request"}, finding.FirstSeenAt)
		}
	}

	return snapshot.PendingAction{}
}

func runEffect(run observation.WorkflowRun) *snapshot.EffectBinding {
	if !operation.ValidRepository(run.Repository) || run.ID <= 0 || run.Attempt <= 0 || len(run.HeadSHA) != 40 {
		return nil
	}

	if _, err := hex.DecodeString(run.HeadSHA); err != nil || run.HeadSHA != strings.ToLower(run.HeadSHA) {
		return nil
	}

	return &snapshot.EffectBinding{
		Run: &operation.EffectTargetRun{Repository: run.Repository, ID: run.ID, Attempt: run.Attempt}, HeadSHA: run.HeadSHA,
	}
}

func scanAction(parent, repository, finding string, action operation.Action, title, summary string, effect *snapshot.EffectBinding, createdAt time.Time) snapshot.PendingAction {
	// EffectBinding contains only strings and integers, so it always marshals.
	target, _ := json.Marshal(effect)
	binding := sha256.Sum256([]byte(strings.Join([]string{repository, finding, string(action), string(target)}, "\x00")))

	return snapshot.PendingAction{
		ID: scanActionPrefix + hex.EncodeToString(binding[:16]), OperationID: parent, Repository: repository, FindingID: finding,
		Kind: string(action), Title: title, Summary: operation.Diagnostic(summary), Effect: effect,
		State: snapshot.ActionPending, BindingHash: "sha256:" + hex.EncodeToString(binding[:]), CreatedAt: createdAt,
	}
}

func (r *reduction) projectOperatorControls() {
	dashboard := &r.state.Dashboard
	controls := []snapshot.Control{{Action: string(operation.ActionScan), Enabled: true}}

	for _, action := range dashboard.PendingActions {
		if action.State != snapshot.ActionPending {
			continue
		}

		parent := r.state.Operations[action.OperationID].Operation
		if parent.ID == "" {
			for _, item := range dashboard.Operations {
				if item.ID == action.OperationID {
					parent = item

					break
				}
			}
		}

		for _, verb := range pendingVerbs(dashboard, action, parent) {
			if verb != operation.ActionReject && expiredAction(action, r.now) {
				continue
			}

			if (verb == operation.ActionApprove || verb == operation.ActionRevise) && !snapshot.CanRepair(dashboard.Findings, dashboard.Classifications, action.Repository, action.FindingID) {
				continue
			}

			controls = append(controls, snapshot.Control{Action: string(verb), SubjectID: action.ID, BindingHash: action.BindingHash, Enabled: true})
		}
	}

	retried := make(map[string]bool)

	for _, op := range dashboard.Operations {
		if op.Kind == operation.KindDecision && op.Outcome == operation.OutcomeRetryRequested {
			retried[op.Lineage.RetryOf] = true
		}
	}

	for _, op := range dashboard.Operations {
		if op.Kind == operation.KindRepair && op.Status.Terminal() && op.OperatorRetryAllowed && !retried[op.ID] &&
			snapshot.CanRepair(dashboard.Findings, dashboard.Classifications, op.Subject.Repository, op.Subject.FindingID) {
			controls = append(controls, snapshot.Control{Action: string(operation.ActionRetry), SubjectID: op.ID, Enabled: true})
		}
	}

	slices.SortFunc(controls, func(left, right snapshot.Control) int {
		return strings.Compare(left.SubjectID+"\x00"+left.Action, right.SubjectID+"\x00"+right.Action)
	})
	dashboard.AllowedControls = controls
}

func pendingVerbs(dashboard *snapshot.Dashboard, action snapshot.PendingAction, parent snapshot.Operation) []operation.Action {
	switch action.Kind {
	case "proposal-approval":
		if action.Review == nil || action.ProposalID == "" {
			return nil
		}

		if parent.Budget != nil && parent.Budget.UsedIterations > 0 && parent.Budget.UsedIterations < operation.MaxRepairIterations {
			return []operation.Action{operation.ActionApprove, operation.ActionReject, operation.ActionRevise}
		}

		return []operation.Action{operation.ActionApprove, operation.ActionReject}
	case string(operation.ActionEnable), string(operation.ActionNotify):
		if snapshot.AutomaticEffectCurrent(*dashboard, action) {
			return []operation.Action{operation.Action(action.Kind)}
		}
	case string(operation.ActionRerun), string(operation.ActionCancel):
		if action.Effect != nil {
			return []operation.Action{operation.Action(action.Kind)}
		}
	}

	return nil
}

func expiredAction(action snapshot.PendingAction, now time.Time) bool {
	return action.EvidenceStale || (!action.ExpiresAt.IsZero() && !now.Before(action.ExpiresAt))
}
