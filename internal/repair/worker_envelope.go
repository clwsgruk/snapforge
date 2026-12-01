package repair

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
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

	if result.StatsPath != "" {
		statsDigest, err := digestWorkerFile(result.StatsPath)
		if err != nil {
			return operation.Envelope{}, fmt.Errorf("hash repair statistics: %w", err)
		}

		envelope.Evidence = append(envelope.Evidence, operation.EvidenceRef{
			Name: repairEvidenceName("repair-attempts", request.OperationID, run), Kind: "repair-attempts", Digest: statsDigest,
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
			Name: repairEvidenceName("repair-candidate", request.OperationID, run), Kind: "repair-candidate", Digest: candidateDigest,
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
	expected := operation.Expected{
		OperationID: request.OperationID, Kind: operation.KindRepair, Run: request.Run,
		RepairIteration: request.RepairIteration, Subject: request.subject(), Lineage: request.Lineage,
		RequestID: request.RequestID, StepOutcome: stepOutcome, OccurredAt: occurredAt,
	}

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

	if err == nil && envelope.Outcome != operation.OutcomeValidated {
		if slices.ContainsFunc(envelope.Evidence, func(evidence operation.EvidenceRef) bool {
			return evidence.Kind == "repair-candidate"
		}) {
			err = fmt.Errorf("%w: non-validated repair references a staging candidate", errRepairCandidateBinding)
		}
	}

	if err != nil {
		return operation.FailureRecord(expected, err)
	}

	return envelope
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

func encodeRepairEnvelope(envelope operation.Envelope) ([]byte, error) {
	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}

// NormalizeWorker writes a validated envelope or a typed worker-error envelope.
func NormalizeWorker(request Request, inputPath, candidatePath, outputPath string, stepOutcome operation.StepOutcome, occurredAt time.Time) error {
	raw, err := workerprocess.ReadOptionalFile(inputPath, operation.MaxEnvelopeBytes)
	if err != nil {
		raw = nil // Missing or unreadable worker output is normalized as worker-error.
	}

	return writeWorkerEnvelope(outputPath, normalizeRepairEnvelope(raw, request, candidatePath, stepOutcome, occurredAt))
}

func writeWorkerEnvelope(path string, envelope operation.Envelope) error {
	data, err := encodeRepairEnvelope(envelope)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(path, data)
}
