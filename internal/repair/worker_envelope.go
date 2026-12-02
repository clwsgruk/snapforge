package repair

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

var errRepairCandidateBinding = errors.New("invalid repair candidate binding")

func newRepairEnvelope(request Request, result LoopResult, occurredAt time.Time) (operation.Envelope, error) {
	run := request.Run
	envelope := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, OperationID: request.OperationID, Kind: operation.KindRepair,
		Run: &run, RepairIteration: result.RepairIteration, Status: result.Outcome.Status(), Outcome: result.Outcome,
		Reason: operation.Diagnostic(result.Reason), OccurredAt: occurredAt.UTC(), Subject: request.subject(),
		OperatorRetryAllowed: result.Outcome.Retryable(), Lineage: request.Lineage, RequestID: request.RequestID,
		Evidence: []operation.EvidenceRef{}, RepairAttempts: repairAttemptSummaries(result),
	}

	if result.StatsPath != "" && !isInlineRepair(run.Workflow) {
		statsDigest, err := digestWorkerFile(result.StatsPath)
		if err != nil {
			return operation.Envelope{}, fmt.Errorf("hash repair statistics: %w", err)
		}

		envelope.Evidence = append(envelope.Evidence, operation.EvidenceRef{
			Name: repairEvidenceName(statisticsEvidenceKind, request.OperationID, run), Kind: statisticsEvidenceKind, Digest: statsDigest,
			RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: occurredAt.UTC().Add(60 * 24 * time.Hour), Redacted: true,
		})
	}

	candidateDigest := ""

	if result.Outcome == operation.OutcomeValidated {
		if result.Candidate == nil || result.CandidatePath == "" {
			return operation.Envelope{}, fmt.Errorf("%w: validated repair has no candidate bundle", errRepairCandidateBinding)
		}

		var err error

		candidateDigest, err = digestWorkerFile(result.CandidatePath)
		if err != nil {
			return operation.Envelope{}, fmt.Errorf("hash repair candidate: %w", err)
		}

		envelope.Evidence = append(envelope.Evidence, operation.EvidenceRef{
			Name: repairEvidenceName(candidateEvidenceKind, request.OperationID, run), Kind: candidateEvidenceKind, Digest: candidateDigest,
			RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: occurredAt.UTC().Add(60 * 24 * time.Hour), Redacted: true,
		})
	} else if result.Candidate != nil || result.CandidatePath != "" {
		return operation.Envelope{}, fmt.Errorf("%w: non-validated repair produced a candidate bundle", errRepairCandidateBinding)
	}

	envelope.EventID = repairEventID(envelope, candidateDigest)
	if err := envelope.Validate(); err != nil {
		return operation.Envelope{}, err
	}

	if result.Outcome == operation.OutcomeValidated {
		if err := result.Candidate.ValidateForEnvelope(envelope, candidateDigest); err != nil {
			return operation.Envelope{}, err
		}

		if err := checkCandidateAttemptSummary(envelope, *result.Candidate); err != nil {
			return operation.Envelope{}, err
		}
	}

	return envelope, nil
}

func repairAttemptSummaries(result LoopResult) []operation.RepairAttemptSummary {
	if len(result.Attempts) == 0 {
		return nil
	}

	summaries := make([]operation.RepairAttemptSummary, 0, len(result.Attempts))

	for _, attempt := range result.Attempts {
		outcome := operation.RepairAttemptOutcome(result.Outcome)
		if attempt.Status == "rejected" {
			outcome = operation.RepairAttemptRejected
		}

		summary := operation.RepairAttemptSummary{
			Iteration: attempt.Iteration, Outcome: outcome, Agent: attempt.Agent,
			StartedAt: attempt.StartedAt, CompletedAt: attempt.CompletedAt, PatchDigest: attempt.PatchDigest,
		}
		for _, validator := range attempt.Validators {
			summary.Validators = append(summary.Validators, operation.RepairValidatorSummary{
				Name: validator.ValidatorID, Status: validator.Status, Diagnostic: validator.Diagnostic,
			})
		}

		summaries = append(summaries, summary)
	}

	return summaries
}

func normalizeRepairEnvelope(raw []byte, request Request, candidatePath string, stepOutcome operation.StepOutcome, occurredAt time.Time) operation.Envelope {
	expected := request.expected(stepOutcome, occurredAt)

	envelope, err := operation.Normalize(raw, expected)
	if err == nil && envelope.Staging != nil {
		err = fmt.Errorf("%w: validation worker cannot report target staging", errRepairCandidateBinding)
	}

	if err == nil && envelope.Outcome == operation.OutcomeValidated {
		var candidate operation.RepairCandidate

		candidate, _, err = VerifyRepairCandidateBundle(candidatePath, envelope)
		if err == nil {
			err = checkCandidateAttemptSummary(envelope, candidate)
		}
	}

	if err == nil {
		err = validateWorkerEvidence(envelope)
	}

	if err != nil {
		return operation.FailureRecord(expected, err)
	}

	return envelope
}

func (r Request) expected(stepOutcome operation.StepOutcome, occurredAt time.Time) operation.Expected {
	return operation.Expected{
		OperationID: r.OperationID, Kind: operation.KindRepair, Run: r.Run,
		RepairIteration: r.RepairIteration, Subject: r.subject(), Lineage: r.Lineage,
		RequestID: r.RequestID, StepOutcome: stepOutcome, OccurredAt: occurredAt,
	}
}

func checkCandidateAttemptSummary(envelope operation.Envelope, candidate operation.RepairCandidate) error {
	if len(envelope.RepairAttempts) == 0 {
		return nil // Retained envelopes from earlier workers predate the summary.
	}

	final := envelope.RepairAttempts[len(envelope.RepairAttempts)-1]
	if final.PatchDigest != candidate.PatchDigest || final.Agent != candidate.Agent {
		return fmt.Errorf("%w: validated attempt summary disagrees with the manifest", errRepairCandidateBinding)
	}

	return nil
}

func repairEvidenceName(kind, operationID string, run operation.Run) string {
	var builder strings.Builder
	builder.WriteString(kind)
	builder.WriteByte('-')

	for _, character := range operationID {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '.' || character == '_' || character == '-' {
			builder.WriteRune(character)
		} else {
			builder.WriteByte('-')
		}
	}

	return fmt.Sprintf("%s-run-%d-attempt-%d", strings.Trim(builder.String(), "-"), run.ID, run.Attempt)
}

func repairEventID(envelope operation.Envelope, candidateDigest string) string {
	identity := strings.Join([]string{
		envelope.OperationID, envelope.Run.Repository, envelope.Run.Workflow,
		strconv.FormatInt(envelope.Run.ID, 10), strconv.Itoa(envelope.Run.Attempt),
		strconv.Itoa(envelope.RepairIteration), string(envelope.Outcome), candidateDigest,
		envelope.OccurredAt.UTC().Format(time.RFC3339Nano),
	}, "\x00")
	digest := sha256.Sum256([]byte(identity))

	return "evt-" + hex.EncodeToString(digest[:16])
}

func digestWorkerFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}

	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)

	closeErr := file.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return "", err
	}

	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

// NormalizeWorker writes a validated worker result or a typed failure envelope.
func NormalizeWorker(request Request, inputPath, candidatePath, outputPath, githubOutput string, stepOutcome operation.StepOutcome, setupOutcome operation.Outcome, occurredAt time.Time) error {
	envelope, err := normalizedWorkerResult(request, inputPath, candidatePath, stepOutcome, setupOutcome, occurredAt)
	if err != nil {
		return err
	}

	return writeWorkerEnvelopeOutputs(outputPath, githubOutput, envelope, repairEvidenceOutputs)
}

func normalizedWorkerResult(request Request, inputPath, candidatePath string, stepOutcome operation.StepOutcome, setupOutcome operation.Outcome, occurredAt time.Time) (operation.Envelope, error) {
	if stepOutcome == operation.StepSkipped && (setupOutcome == operation.OutcomeAgentImagePullFailed || setupOutcome == operation.OutcomeProviderKeyMissing) {
		return repairSetupFailure(request, setupOutcome, occurredAt)
	}

	raw, err := workerprocess.ReadOptionalFile(inputPath, operation.MaxEnvelopeBytes)
	if err != nil {
		raw = nil // Missing or unreadable worker output is normalized as worker-error.
	}

	return normalizeRepairEnvelope(raw, request, candidatePath, stepOutcome, occurredAt), nil
}

func repairSetupFailure(request Request, outcome operation.Outcome, occurredAt time.Time) (operation.Envelope, error) {
	reason := "The pinned agent image could not be pulled."
	if outcome == operation.OutcomeProviderKeyMissing {
		reason = "The repair-agent environment did not supply an OpenRouter key."
	}

	return newRepairEnvelope(request, LoopResult{
		Outcome: outcome, Reason: reason, RepairIteration: request.RepairIteration,
	}, occurredAt)
}
