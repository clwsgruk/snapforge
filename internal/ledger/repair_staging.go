package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// RepairStagingEvidence checks that the stage names the accepted validation
// terminal and exact candidate on the same repair operation and workflow run.
func RepairStagingEvidence(record OperationRecord, event operation.Envelope) (operation.EvidenceRef, bool) {
	stage, run := event.Staging, event.Run

	repair := record.Operation
	if stage == nil || run == nil || record.TerminalEventID != stage.ValidationEventID ||
		repair.Kind != operation.KindRepair || repair.Outcome != operation.OutcomeValidated ||
		checkOperationBinding(repair, event) != nil || repair.Budget == nil || repair.Budget.UsedIterations != event.RepairIteration {
		return operation.EvidenceRef{}, false
	}

	if !slices.ContainsFunc(repair.Phases, func(phase databranch.Phase) bool {
		return phase.Step != "staging" && sameWorkflowRun(phase.Run, *run) && phase.Run.Attempt == stage.ValidationAttempt
	}) {
		return operation.EvidenceRef{}, false
	}

	for _, evidence := range repair.Evidence {
		if evidence.Kind == "repair-candidate" && evidence.RunID == run.ID &&
			evidence.RunAttempt == stage.ValidationAttempt && evidence.Digest == stage.CandidateDigest {
			return evidence, true
		}
	}

	return operation.EvidenceRef{}, false
}

func (r *reduction) applyRepairStaging(event operation.Envelope, digest string) (bool, error) {
	record, exists := r.state.Operations[event.OperationID]

	evidence, bound := RepairStagingEvidence(record, event)
	if !exists || !bound || (event.Outcome == operation.OutcomeStaged && !event.OccurredAt.Before(evidence.ExpiresAt)) {
		return false, fmt.Errorf("%w: staging does not match a published validated candidate", ErrBindingConflict)
	}

	if record.StagingOutcome == operation.OutcomeStaged {
		return false, nil
	}

	record, err := cloneOperationRecord(record)
	if err != nil {
		return false, err
	}

	// A successful result is durable evidence of the fork commit. A newer
	// failure or skip cannot suppress a lost response that later arrives.
	if event.Outcome != operation.OutcomeStaged {
		for _, phase := range record.Operation.Phases {
			if phase.Step == "staging" && phase.Name != recoveredStagingName && (phase.Run.Attempt > event.Run.Attempt ||
				(phase.Run.Attempt == event.Run.Attempt && !phase.CompletedAt.Before(event.OccurredAt))) {
				return false, nil
			}
		}
	}

	record.StagingOutcome = event.Outcome
	if event.OccurredAt.After(record.Operation.UpdatedAt) {
		record.Operation.UpdatedAt = event.OccurredAt
	}

	record.Events = append(record.Events, EventReference{
		EventID: event.EventID, PayloadDigest: digest, OccurredAt: event.OccurredAt, Status: event.Status, Outcome: event.Outcome,
	})
	phase := databranch.Phase{
		Name: "staging", Job: event.Run.Workflow, Step: "staging", Status: PhaseForEvent(event),
		Run: *event.Run, Iteration: event.RepairIteration, StartedAt: event.OccurredAt, CompletedAt: event.OccurredAt,
	}

	index := slices.IndexFunc(record.Operation.Phases, func(prior databranch.Phase) bool {
		return prior.Step == phase.Step && (sameRun(prior.Run, phase.Run) || prior.Name == recoveredStagingName)
	})
	if index < 0 {
		record.Operation.Phases = append(record.Operation.Phases, phase)
	} else {
		record.Operation.Phases[index] = phase
	}

	switch event.Outcome {
	case operation.OutcomeSkippedNoWriteCredential:
		r.state.Dashboard.WritesEnabled = false
	case operation.OutcomeStaged:
		proposal := event.Staging.Proposal

		link := proposal.CompareURL
		if link == "" {
			link = "https://github.com/" + proposal.StagingRepository + "/tree/" + proposal.StagingBranch
		}

		record.Operation.Receipts = append(record.Operation.Receipts, operation.EffectReceipt{
			Effect: operation.EffectStaging, Repository: proposal.StagingRepository, URL: link, RecordedAt: event.OccurredAt,
		})
		r.state.Dashboard.WritesEnabled = true
		r.projectStagedProposal(event, evidence)
	}

	r.state.Operations[event.OperationID] = record
	r.storeOperationProjection(record.Operation)
	r.projectOperatorControls()

	return true, putRecord(r.changes, operationPath(event.OperationID), record)
}

func (r *reduction) projectStagedProposal(event operation.Envelope, evidence operation.EvidenceRef) {
	proposal := event.Staging.Proposal

	// These are validated strings. Expiry and fork identity also affect the
	// approval displayed to the operator and belong in its immutable binding.
	encoded, _ := json.Marshal([]string{
		approvalBindingHash(proposal.BaseSHA, proposal.PatchDigest, evidence.Digest, proposal.StagingCommitSHA), event.OperationID, event.Subject.Repository, event.Subject.FindingID,
		proposal.TreeSHA, proposal.StagingRepository, proposal.StagingBranch, evidence.ExpiresAt.UTC().Format(time.RFC3339Nano),
	})
	digest := sha256.Sum256(encoded)
	proposalID := "proposal-" + hex.EncodeToString(digest[:16])

	action := databranch.PendingAction{
		ID: "action-" + proposalID, Kind: "proposal-approval", Repository: event.Subject.Repository,
		FindingID: event.Subject.FindingID, OperationID: event.OperationID, ProposalID: proposalID,
		Title: "Review staged repair", Summary: proposal.PRTitle, State: databranch.ActionPending,
		BindingHash: "sha256:" + hex.EncodeToString(digest[:]), CreatedAt: event.OccurredAt, ExpiresAt: evidence.ExpiresAt,
		Review: &databranch.ProposalReview{
			BaseSHA: proposal.BaseSHA, PatchDigest: proposal.PatchDigest, ValidationDigest: evidence.Digest,
			StagingRepository: proposal.StagingRepository, StagingBranch: proposal.StagingBranch, StagingCommitSHA: proposal.StagingCommitSHA,
		},
	}
	for _, finding := range r.state.Dashboard.Findings {
		if finding.ID == event.Subject.FindingID && finding.Repository == event.Subject.Repository {
			action.Review.FailureURL = finding.SourceURL

			break
		}
	}

	r.state.Dashboard.PendingActions = append(r.state.Dashboard.PendingActions, action)
	slices.SortFunc(r.state.Dashboard.PendingActions, func(left, right databranch.PendingAction) int {
		return strings.Compare(left.ID, right.ID)
	})
}

// approvalBindingHash retains the ordered encoding used by persisted approvals.
func approvalBindingHash(baseSHA, patchDigest, validationDigest, stagingCommitSHA string) string {
	payload, _ := json.Marshal([]string{baseSHA, patchDigest, validationDigest, stagingCommitSHA}) // Strings always encode.
	hash := sha256.Sum256(payload)

	return hex.EncodeToString(hash[:])
}
