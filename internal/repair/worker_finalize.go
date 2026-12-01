package repair

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	candidateEvidenceKind  = "repair-candidate"
	statisticsEvidenceKind = "repair-attempts"
)

var errRepairEvidence = errors.New("invalid repair evidence")

// EvidenceUpload records the result and artifact ID of one native Actions upload.
type EvidenceUpload struct {
	Outcome operation.StepOutcome
	ID      string
}

// Finalization binds the normalized result to its uploaded evidence.
type Finalization struct {
	InputPath, OutputPath, CandidatePath, StatsPath, GitHubOutput string
	Candidate, Stats                                              EvidenceUpload
}

// Write validates the normalized envelope, attaches successful upload IDs, and
// emits the final outcome after writing the durable envelope. Failed evidence
// produces a retryable worker error bound to the original dispatch.
func (f Finalization) Write(request Request) error {
	raw, err := workerprocess.ReadFile(f.InputPath, operation.MaxEnvelopeBytes)
	if err != nil {
		return fmt.Errorf("read normalized repair envelope: %w", err)
	}

	expected := request.expected(operation.StepFailure, time.Time{})

	envelope, err := operation.Normalize(raw, expected)
	if err != nil {
		return fmt.Errorf("verify normalized repair envelope: %w", err)
	}

	if envelope.Staging != nil {
		return fmt.Errorf("%w: validation worker cannot report target staging", errRepairCandidateBinding)
	}

	if err := f.bindEvidence(&envelope); err != nil {
		expected.OccurredAt = envelope.OccurredAt
		envelope = operation.FailureRecord(expected, err)
	}

	if err := writeWorkerEnvelopeOutputs(f.OutputPath, f.GitHubOutput, envelope, repairEvidenceOutputs); err != nil {
		return err
	}

	_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Repair\n\nOutcome **%s** · iteration %d of %d",
		envelope.Outcome, envelope.RepairIteration, operation.MaxRepairIterations)) // Summary attachment is best effort.

	return nil
}

func (f Finalization) bindEvidence(envelope *operation.Envelope) error {
	if err := validateWorkerEvidence(*envelope); err != nil {
		return err
	}

	seenIDs := make(map[int64]bool, len(envelope.Evidence))
	for index := range envelope.Evidence {
		evidence := &envelope.Evidence[index]
		upload, path := f.uploadEvidence(evidence.Kind)

		id, err := upload.bind(*evidence, path)
		if err != nil {
			return err
		}

		if seenIDs[id] {
			return fmt.Errorf("%w: duplicate upload ID", errRepairEvidence)
		}

		seenIDs[id] = true
		evidence.ArtifactID = id
	}

	return nil
}

func (f Finalization) uploadEvidence(kind string) (EvidenceUpload, string) {
	if kind == candidateEvidenceKind {
		return f.Candidate, f.CandidatePath
	}

	return f.Stats, f.StatsPath
}

func (u EvidenceUpload) bind(evidence operation.EvidenceRef, path string) (int64, error) {
	id, err := strconv.ParseInt(u.ID, 10, 64)
	if u.Outcome != operation.StepSuccess || err != nil || id <= 0 || strconv.FormatInt(id, 10) != u.ID {
		return 0, fmt.Errorf("%w: required %s upload failed", errRepairEvidence, evidence.Kind)
	}

	digest, err := digestWorkerFile(path)
	if err != nil || digest != evidence.Digest {
		return 0, fmt.Errorf("%w: %s file does not match its recorded digest", errRepairEvidence, evidence.Kind)
	}

	return id, nil
}

func validateWorkerEvidence(envelope operation.Envelope) error {
	found := make(map[string]bool, len(envelope.Evidence))
	for _, evidence := range envelope.Evidence {
		if evidence.Kind != candidateEvidenceKind && evidence.Kind != statisticsEvidenceKind {
			return fmt.Errorf("%w: unexpected evidence kind", errRepairEvidence)
		}

		if found[evidence.Kind] || evidence.Name != repairEvidenceName(evidence.Kind, envelope.OperationID, *envelope.Run) ||
			evidence.RunID != envelope.Run.ID || evidence.RunAttempt != envelope.Run.Attempt || evidence.ArtifactID != 0 {
			return fmt.Errorf("%w: duplicate or mismatched %s reference", errRepairEvidence, evidence.Kind)
		}

		found[evidence.Kind] = true
	}

	if found[candidateEvidenceKind] != (envelope.Outcome == operation.OutcomeValidated) {
		return fmt.Errorf("%w: candidate reference must match validation outcome", errRepairEvidence)
	}

	return nil
}

func repairEvidenceOutputs(envelope operation.Envelope) map[string]string {
	outputs := repairEnvelopeOutputs(envelope)
	outputs["validated"] = strconv.FormatBool(envelope.Outcome == operation.OutcomeValidated)
	outputs["candidate-artifact"] = ""
	outputs["candidate-digest"] = ""
	outputs["candidate-iteration"] = "0"
	outputs["stats-artifact"] = ""

	for _, evidence := range envelope.Evidence {
		if evidence.Kind == candidateEvidenceKind {
			outputs["candidate-artifact"] = evidence.Name
			outputs["candidate-digest"] = evidence.Digest
			outputs["candidate-iteration"] = strconv.Itoa(envelope.RepairIteration)
		}

		if evidence.Kind == statisticsEvidenceKind {
			outputs["stats-artifact"] = evidence.Name
		}
	}

	return outputs
}

func repairEnvelopeOutputs(envelope operation.Envelope) map[string]string {
	return map[string]string{
		"event-id": envelope.EventID, "outcome": string(envelope.Outcome),
		"run-attempt": strconv.Itoa(envelope.Run.Attempt),
	}
}

func writeWorkerEnvelopeOutputs(path, githubOutput string, envelope operation.Envelope, outputs func(operation.Envelope) map[string]string) error {
	if err := workerprocess.WriteEnvelope(path, envelope); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(githubOutput, outputs(envelope))
}
