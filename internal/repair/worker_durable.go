package repair

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

type contentsReader interface {
	RawContents(context.Context, string, string, string) ([]byte, error)
}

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
	if !isInlineRepair(options.Run.Workflow) || !operation.ValidIdentifier(options.OperationID) ||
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

	record, err := readRepairRecord(ctx, client, options.Run.Repository, revision.SHA, options.OperationID)
	if err != nil {
		return operation.Envelope{}, err
	}

	if !stagingClaimOwns(record, options) {
		return operation.Envelope{}, errStagingPublication
	}

	if record.StagingOutcome == operation.OutcomeStaged {
		return operation.Envelope{}, nil
	}

	validation, data, err := readDurableCandidate(ctx, client, options.Run.Repository, revision.SHA, record)
	if err != nil {
		return operation.Envelope{}, err
	}

	audit, err := readRepairAudit(ctx, client, options.Run.Repository, revision.SHA, validation.EventID)
	if err != nil {
		return operation.Envelope{}, err
	}

	archive := filepath.Join(options.WorkDir, "candidate.zip")
	if err := workerprocess.WriteFile(archive, data); err != nil {
		return operation.Envelope{}, err
	}

	stager := GitHubStager{Owner: "clwsgruk", WorkspaceRoot: options.WorkDir}

	return stagePublishedRepair(ctx, stager, record, audit, validation, stageOptions{
		attempt: options.Run.Attempt, archive: archive, root: options.WorkDir, canWrite: options.CanWrite, now: time.Now().UTC(),
		authorize: func(ctx context.Context, expiresAt time.Time) error {
			return authorizeDurableStage(ctx, client, options, record.Operation.Owner, expiresAt)
		},
	})
}

func stagingClaimOwns(record ledger.OperationRecord, options DurableStaging) bool {
	owner := record.Operation.Owner

	return owner != nil && owner.Ref == "refs/heads/gha" && owner.Owns(options.Run) &&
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

	record, err := readRepairRecord(ctx, client, options.Run.Repository, revision.SHA, options.OperationID)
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

func readRepairRecord(ctx context.Context, r contentsReader, repository, revision, id string) (ledger.OperationRecord, error) {
	data, err := r.RawContents(ctx, repository, "operations/"+id+".json", revision)
	if err != nil {
		return ledger.OperationRecord{}, fmt.Errorf("read durable repair operation: %w", err)
	}

	return ledger.DecodeOperationRecord(data)
}

func readRepairAudit(ctx context.Context, r contentsReader, repository, revision, eventID string) (ledger.AuditRecord, error) {
	data, err := r.RawContents(ctx, repository, "audit/index/"+eventID+".json", revision)
	if err != nil {
		return ledger.AuditRecord{}, fmt.Errorf("read durable validation audit: %w", err)
	}

	return ledger.DecodeAuditRecord(data)
}

func readDurableCandidate(ctx context.Context, r contentsReader, repository, revision string, record ledger.OperationRecord) (operation.Envelope, []byte, error) {
	owner := record.Operation.Owner

	id, eventID := record.Operation.ID, record.TerminalEventID
	if record.Operation.Kind != operation.KindRepair || owner == nil || !operation.ValidIdentifier(id) || !operation.ValidIdentifier(eventID) {
		return operation.Envelope{}, nil, errStagingPublication
	}

	raw, err := r.RawContents(ctx, repository, operation.EvidencePath(id, eventID, "envelope.json"), revision)
	if err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("read published validation: %w", err)
	}

	envelope, err := operation.Decode(raw)
	if err != nil || envelope.EventID != eventID || envelope.OperationID != id || envelope.Subject != record.Operation.Subject ||
		!envelope.EligibleForStaging() || !owner.Owns(*envelope.Run) {
		return operation.Envelope{}, nil, errStagingPublication
	}

	if err := verifyValidationReceipt(ctx, r, repository, revision, envelope); err != nil {
		return operation.Envelope{}, nil, err
	}

	archive, err := r.RawContents(ctx, repository, operation.EvidencePath(id, eventID, "candidate.zip"), revision)
	if err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("read published candidate: %w", err)
	}

	if _, err := operation.DecodeCandidateBundle(archive, envelope); err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("verify durable candidate: %w", err)
	}

	return envelope, archive, nil
}

func verifyValidationReceipt(ctx context.Context, r contentsReader, repository, revision string, envelope operation.Envelope) error {
	path := fmt.Sprintf("publication/results/%d/%d/repair/%s.json", envelope.Run.ID, envelope.Run.Attempt, envelope.OperationID)

	data, err := r.RawContents(ctx, repository, path, revision)
	if err != nil {
		return fmt.Errorf("read validation receipt: %w", err)
	}

	var receipt ledger.ResultReceipt
	if err := json.Unmarshal(data, &receipt); err != nil || receipt.SchemaVersion != ledger.RecordSchemaVersion || !receipt.Accepted ||
		receipt.EventID != envelope.EventID || receipt.Outcome != operation.OutcomeValidated ||
		receipt.Handoff.OperationID != envelope.OperationID || receipt.Handoff.Phase != ledger.PhaseRepair ||
		receipt.Handoff.RunID != envelope.Run.ID || receipt.Handoff.RunAttempt != envelope.Run.Attempt ||
		receipt.Handoff.ArtifactID <= 0 || !operation.ValidPayloadDigest(receipt.Handoff.PayloadDigest) {
		return errStagingPublication
	}

	return nil
}

func durableRevisionPatch(ctx context.Context, r contentsReader, binding AdmissionBinding, request *Request, revision, filename string, record ledger.OperationRecord, ref operation.EvidenceRef) error {
	envelope, data, err := readDurableCandidate(ctx, r, request.Run.Repository, revision, record)
	if err != nil || !binding.MatchesRevisionEnvelope(envelope, request.Run.Repository, record.TerminalEventID, ref) {
		return fmt.Errorf("verify durable revision candidate: %w", errStagingPublication)
	}

	bundle, err := operation.DecodeCandidateBundle(data, envelope)
	if err != nil {
		return err
	}

	return writeRevisionPatch(request, filename, bundle.Manifest, bundle.Members[operation.RepairCandidatePatchPath])
}

func writeRevisionPatch(request *Request, filename string, manifest operation.RepairCandidate, patch []byte) error {
	if manifest.FailedHeadSHA == "" || manifest.WorkflowPath == "" {
		return ErrInvalidReservation
	}

	request.BaseSHA, request.FailedHeadSHA, request.WorkflowPath = manifest.BaseSHA, manifest.FailedHeadSHA, manifest.WorkflowPath

	return workerprocess.WriteFile(filename, patch)
}
