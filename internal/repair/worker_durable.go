package repair

import (
	"context"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// DurableStaging identifies the accepted validation for the caller's
// repair operation. The worker gets the candidate from verified data.
type DurableStaging struct {
	Run                                           operation.Run
	OperationID, ValidationID, WorkDir, ResultDir string
	ReadToken, GitHubOutput                       string
	CanWrite                                      bool
}

// StageDurable stages an accepted candidate without relying on Actions artifact
// availability, then reports a separate direct publication result.
func StageDurable(ctx context.Context, options DurableStaging) error {
	if !operation.RepairProducer(options.Run.Workflow) || !operation.ValidIdentifier(options.OperationID) ||
		!operation.ValidIdentifier(options.ValidationID) || options.WorkDir == "" || options.ResultDir == "" {
		return errStageOptions
	}

	client, err := github.NewWithToken(github.Options{AuthToken: options.ReadToken})
	if err != nil {
		return err
	}

	result, err := stageDurable(ctx, client, options)
	if err != nil || result.EventID == "" {
		return err
	}

	return writeResultEnvelope(options.ResultDir, options.GitHubOutput, result)
}

func stageDurable(ctx context.Context, client *github.Client, options DurableStaging) (operation.Envelope, error) {
	revision, err := readAdmittedRevision(ctx, client, options.Run.Repository)
	if err != nil {
		return operation.Envelope{}, err
	}

	record, err := (databranch.Reader{Repository: options.Run.Repository}).OperationAt(ctx, client, revision.SHA, options.OperationID)
	if err != nil {
		return operation.Envelope{}, err
	}

	if !stagingClaimOwns(record, options) {
		return operation.Envelope{}, errStagingPublication
	}

	if record.StagingOutcome == operation.OutcomeStaged {
		return operation.Envelope{}, nil
	}

	candidate, err := readDurableCandidate(ctx, client, options.Run.Repository, revision.SHA, record)
	if err != nil {
		return operation.Envelope{}, err
	}

	audit, err := (databranch.Reader{Repository: options.Run.Repository}).EventAt(ctx, client, revision.SHA, candidate.validation.EventID)
	if err != nil {
		return operation.Envelope{}, err
	}

	stager := GitHubStager{Owner: "clwsgruk", WorkspaceRoot: options.WorkDir}

	return stagePublishedRepair(ctx, stager, record, audit, candidate, stageOptions{
		attempt: options.Run.Attempt, root: options.WorkDir, canWrite: options.CanWrite, now: time.Now().UTC(),
		authorize: func(ctx context.Context, expiresAt time.Time) error {
			return authorizeDurableStage(ctx, client, options, record.Operation.Owner, expiresAt)
		},
	})
}

func stagingClaimOwns(record databranch.OperationRecord, options DurableStaging) bool {
	owner := record.Operation.Owner

	return owner.Authorizes(options.Run) &&
		record.Operation.ID == options.OperationID && record.TerminalEventID == options.ValidationID &&
		record.Operation.Outcome == operation.OutcomeValidated
}

func authorizeDurableStage(ctx context.Context, client *github.Client, options DurableStaging, owner *operation.ClaimOwner, expiresAt time.Time) error {
	if !time.Now().Before(expiresAt) {
		return ErrStagingObsolete
	}

	revision, err := readAdmittedRevision(ctx, client, options.Run.Repository)
	if err != nil {
		return err
	}

	record, err := (databranch.Reader{Repository: options.Run.Repository}).OperationAt(ctx, client, revision.SHA, options.OperationID)
	if err != nil {
		return err
	}

	subject := record.Operation.Subject
	if !stagingClaimOwns(record, options) || *record.Operation.Owner != *owner || record.StagingOutcome == operation.OutcomeStaged ||
		!databranch.CanRepair(revision.Dashboard.Findings, revision.Dashboard.Classifications, subject.Repository, subject.FindingID) ||
		!time.Now().Before(expiresAt) {
		return ErrStagingObsolete
	}

	return nil
}

// durableCandidate pairs a published validation with the bundle verified against it.
type durableCandidate struct {
	validation operation.Envelope
	bundle     operation.CandidateBundle
}

func readDurableCandidate(ctx context.Context, r databranch.ContentsReader, repository, revision string, record databranch.OperationRecord) (durableCandidate, error) {
	owner := record.Operation.Owner

	id, eventID := record.Operation.ID, record.TerminalEventID
	if record.Operation.Kind != operation.KindRepair || owner == nil || !operation.ValidIdentifier(id) || !operation.ValidIdentifier(eventID) {
		return durableCandidate{}, errStagingPublication
	}

	raw, err := r.RawContents(ctx, repository, databranch.EvidencePath(id, eventID, "envelope.json"), revision)
	if err != nil {
		return durableCandidate{}, fmt.Errorf("read published validation: %w", err)
	}

	envelope, err := operation.Decode(raw)
	if err != nil || envelope.EventID != eventID || envelope.OperationID != id || envelope.Subject != record.Operation.Subject ||
		!envelope.EligibleForStaging() || !owner.Owns(*envelope.Run) {
		return durableCandidate{}, errStagingPublication
	}

	if err := verifyValidationReceipt(ctx, r, repository, revision, envelope); err != nil {
		return durableCandidate{}, err
	}

	archive, err := r.RawContents(ctx, repository, databranch.EvidencePath(id, eventID, "candidate.zip"), revision)
	if err != nil {
		return durableCandidate{}, fmt.Errorf("read published candidate: %w", err)
	}

	bundle, err := operation.DecodeCandidateBundle(archive, envelope)
	if err != nil {
		return durableCandidate{}, fmt.Errorf("verify durable candidate: %w", err)
	}

	return durableCandidate{validation: envelope, bundle: bundle}, nil
}

func verifyValidationReceipt(ctx context.Context, r databranch.ContentsReader, repository, revision string, envelope operation.Envelope) error {
	want := databranch.ResultHandoff{RunID: envelope.Run.ID, RunAttempt: envelope.Run.Attempt, Phase: databranch.PhaseRepair, OperationID: envelope.OperationID}

	receipt, err := (databranch.Reader{Repository: repository}).ResultAt(ctx, r, revision, want)
	if err != nil {
		return fmt.Errorf("read validation receipt: %w", err)
	}

	if !receipt.Accepted || receipt.EventID != envelope.EventID || receipt.Outcome != operation.OutcomeValidated {
		return errStagingPublication
	}

	return nil
}

func durableRevisionPatch(ctx context.Context, r databranch.ContentsReader, binding AdmissionBinding, request *Request, revision, filename string, record databranch.OperationRecord, ref operation.EvidenceRef) error {
	candidate, err := readDurableCandidate(ctx, r, request.Run.Repository, revision, record)
	if err != nil || !binding.MatchesRevisionEnvelope(candidate.validation, request.Run.Repository, record.TerminalEventID, ref) {
		return fmt.Errorf("verify durable revision candidate: %w", errStagingPublication)
	}

	bundle := candidate.bundle

	return writeRevisionPatch(request, filename, bundle.Manifest, bundle.Members[operation.RepairCandidatePatchPath])
}

func writeRevisionPatch(request *Request, filename string, manifest operation.RepairCandidate, patch []byte) error {
	if manifest.FailedHeadSHA == "" || manifest.WorkflowPath == "" {
		return ErrInvalidReservation
	}

	request.BaseSHA, request.FailedHeadSHA, request.WorkflowPath = manifest.BaseSHA, manifest.FailedHeadSHA, manifest.WorkflowPath

	return workerprocess.WriteFile(filename, patch)
}
