package ledger

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const recoveredStagingName = "Staging outcome unconfirmed"

// RecoveryReceipt reports the bounded inspection and its accepted fallbacks.
// Empty sweeps return the inspected head and make no data ref update.
type RecoveryReceipt struct {
	SchemaVersion string        `json:"schema_version"`
	Recorder      operation.Run `json:"recorder"`
	InspectedHead string        `json:"inspected_head"`
	Outstanding   int           `json:"outstanding"`
	Awaiting      int           `json:"awaiting"`
	LookupIssues  int           `json:"lookup_issues"`
	EventIDs      []string      `json:"event_ids"`
	CommitSHA     string        `json:"commit_sha,omitempty"`
}

// RecoverClaims verifies the maintenance attempt, reads its owning jobs and
// commits a bounded batch of provisional outcomes. Ref races repeat inspection
// against a fresh trusted head, preserving any accepted worker result.
func (p *Publisher) RecoverClaims(ctx context.Context, runID int64, attempt int) (RecoveryReceipt, error) {
	if p.API == nil || p.VerifyHead == nil {
		return RecoveryReceipt{}, errPublisherAPI
	}

	if runID <= 0 || attempt <= 0 {
		return RecoveryReceipt{}, fmt.Errorf("%w: maintenance coordinates are required", ErrArtifactBinding)
	}

	verified, err := p.API.verifyDirectRun(ctx, ResultHandoff{RunID: runID, RunAttempt: attempt, Phase: PhaseRecovery})
	if err != nil {
		return RecoveryReceipt{}, err
	}

	recorder := operation.Run{Repository: verified.Repository, Workflow: verified.Workflow, ID: runID, Attempt: attempt}

	path := fmt.Sprintf("publication/recovery/%d/%d.json", runID, attempt)
	for try := 1; try <= p.maxAttempts(); try++ {
		receipt, retry, err := p.recoverClaimsAtHead(ctx, recorder, path, verified.CreatedAt)
		if err != nil || !retry {
			return receipt, err
		}

		if err := sleepContext(ctx, p.retryDelay(try)); err != nil {
			return RecoveryReceipt{}, err
		}
	}

	return RecoveryReceipt{}, ErrPublicationNotConfirmed
}

func (p *Publisher) recoverClaimsAtHead(ctx context.Context, recorder operation.Run, path string, createdAt time.Time) (RecoveryReceipt, bool, error) {
	head, err := p.directHead(ctx)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	receipt, found, err := p.API.recoveryReceipt(ctx, head, path, recorder)
	if found || err != nil {
		return receipt, false, err
	}

	base, err := p.loadForRun(ctx, head, createdAt, nil)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	inspection, err := inspectClaims(ctx, p.API, base.Dashboard, recorder)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	receipt = RecoveryReceipt{
		SchemaVersion: RecordSchemaVersion, Recorder: recorder, InspectedHead: head.CommitSHA,
		Outstanding: inspection.Outstanding, Awaiting: inspection.Awaiting, LookupIssues: inspection.LookupIssues, EventIDs: []string{},
	}
	if len(inspection.Events) == 0 {
		return receipt, false, nil
	}

	base, err = p.API.Load(ctx, head, inspection.Events)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	change, err := applyClaimRecovery(base, &receipt, inspection.Events, path, p.Options)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	if len(receipt.EventIDs) == 0 {
		return receipt, false, nil
	}

	commit, err := p.commitChange(ctx, head, change)
	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	current, err := p.API.recheckClaimRuns(ctx, inspection.Events)
	if err != nil || !current {
		return RecoveryReceipt{}, !current && err == nil, err
	}

	if err := p.API.updateDataRef(ctx, commit); err != nil {
		return RecoveryReceipt{}, true, nil
	}

	receipt.CommitSHA = commit

	return receipt, false, nil
}

// recheckClaimRuns narrows the race with a new Actions attempt. A newly
// queued rerun invalidates the entire uncommitted inspection.
func (a *GitAPI) recheckClaimRuns(ctx context.Context, events []operation.Envelope) (bool, error) {
	seen := make(map[int64]bool)

	for _, event := range events {
		run := *event.Run
		if seen[run.ID] {
			continue
		}

		seen[run.ID] = true

		latest, err := a.workflowRun(ctx, run.ID, 0)
		if err != nil {
			return false, err
		}

		if latest.ID != run.ID || latest.Attempt != run.Attempt || latest.Status != "completed" ||
			latest.Path != ".github/workflows/"+run.Workflow || latest.HeadRepository != run.Repository || latest.HeadBranch != "gha" {
			return false, nil
		}
	}

	return true, nil
}

func (a *GitAPI) recoveryReceipt(ctx context.Context, head Head, path string, recorder operation.Run) (RecoveryReceipt, bool, error) {
	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return RecoveryReceipt{}, false, nil
	}

	if err != nil {
		return RecoveryReceipt{}, false, err
	}

	var receipt RecoveryReceipt
	if err := decodeRecord(data, &receipt); err != nil {
		return RecoveryReceipt{}, false, err
	}

	if receipt.SchemaVersion != RecordSchemaVersion || receipt.Recorder != recorder || !validCommitSHA(receipt.InspectedHead) ||
		len(receipt.EventIDs) == 0 || len(receipt.EventIDs) > maxRecoveryEvents {
		return RecoveryReceipt{}, false, ErrBindingConflict
	}

	receipt.CommitSHA, err = a.recordCommit(ctx, head, path)

	return receipt, err == nil, err
}

func applyClaimRecovery(base State, receipt *RecoveryReceipt, events []operation.Envelope, path string, options Options) (Change, error) {
	if len(events) > maxRecoveryEvents {
		return Change{}, ErrBindingConflict
	}

	options = options.withDefaults()

	r := reduction{state: base, changes: make(map[string]Record), options: options, now: options.Now().UTC(), direct: true}
	for _, event := range events {
		item := r.state.Operations[event.OperationID].Operation
		if !ownedRecoveryMatches(item, event, receipt.Recorder) {
			receipt.Awaiting++

			continue
		}

		if _, _, err := r.processEvent(event); err != nil {
			return Change{}, err
		}

		receipt.EventIDs = append(receipt.EventIDs, event.EventID)
	}

	if len(receipt.EventIDs) > 0 {
		if err := putRecord(r.changes, path, receipt); err != nil {
			return Change{}, err
		}
	}

	return r.finish(receipt.EventIDs)
}

func ownedRecoveryMatches(item databranch.Operation, event operation.Envelope, recorder operation.Run) bool {
	if item.Owner == nil || event.Run == nil || event.RecordedBy == nil || *event.RecordedBy != recorder ||
		event.RecoveryPhase == "" || !item.Owner.Owns(*event.Run) || checkOperationBinding(item, event) != nil {
		return false
	}

	if event.RecoveryPhase == operation.RecoveryStage {
		return item.Outcome == operation.OutcomeValidated && !slices.ContainsFunc(item.Phases, func(phase databranch.Phase) bool {
			return phase.Step == "staging"
		})
	}

	return item.Status == operation.StatusPending || item.Status == operation.StatusRunning
}

func (r *reduction) applyMissingStaging(event operation.Envelope, digest string) (bool, error) {
	record := r.state.Operations[event.OperationID]

	updated, err := cloneOperationRecord(record)
	if err != nil {
		return false, err
	}

	updated.Operation.Phases = append(updated.Operation.Phases, databranch.Phase{
		Name: recoveredStagingName, Job: event.Run.Workflow, Step: "staging", Status: PhaseForEvent(event),
		Run: *event.Run, Iteration: event.RepairIteration, CompletedAt: event.OccurredAt,
	})
	updated.Events = append(updated.Events, EventReference{
		EventID: event.EventID, PayloadDigest: digest, OccurredAt: event.OccurredAt, Status: event.Status, Outcome: event.Outcome,
	})
	r.state.Operations[event.OperationID] = updated
	r.storeOperationProjection(updated.Operation)

	return true, putRecord(r.changes, operationPath(event.OperationID), updated)
}
