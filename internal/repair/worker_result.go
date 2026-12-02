package repair

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	candidateEvidenceKind  = "repair-candidate"
	statisticsEvidenceKind = "repair-attempts"
)

var errRepairEvidence = errors.New("invalid repair evidence")

// ResultFiles identifies the trusted files used to publish one repair result.
type ResultFiles struct {
	RawEnvelope, Candidate, Directory, GitHubOutput string
	StepOutcome                                     operation.StepOutcome
	SetupOutcome                                    operation.Outcome
}

// WriteResult builds one bounded, public-safe upload from host-owned output.
func WriteResult(request Request, files ResultFiles, now time.Time) error {
	envelope, err := normalizedWorkerResult(request, files.RawEnvelope, files.Candidate, files.StepOutcome, files.SetupOutcome, now)
	if err != nil {
		return err
	}

	envelope.PublicEvidence, err = collectRoundEvidence(filepath.Join(files.Directory, "public"), envelope.RepairAttempts)
	if err != nil {
		return err
	}

	for _, ref := range envelope.PublicEvidence {
		if envelope.Outcome == operation.OutcomeWorkerError {
			envelope.RepairIteration = max(envelope.RepairIteration, ref.Iteration)
		}
	}

	if envelope.Outcome == operation.OutcomeValidated {
		if err := publishableCandidate(files, envelope); err != nil {
			return err
		}
	}

	return writeResultEnvelope(files.Directory, files.GitHubOutput, envelope)
}

func publishableCandidate(files ResultFiles, envelope operation.Envelope) error {
	data, err := workerprocess.ReadFile(files.Candidate, operation.MaxRepairCandidateZIPBytes)
	if err != nil {
		return err
	}

	if _, err := operation.DecodeCandidateBundle(data, envelope); err != nil {
		return fmt.Errorf("verify public repair candidate: %w", err)
	}

	return workerprocess.WriteFile(filepath.Join(files.Directory, "candidate.zip"), data)
}

func collectRoundEvidence(directory string, attempts []operation.RepairAttemptSummary) ([]operation.PublicEvidenceRef, error) {
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	if len(entries) > operation.MaxPublicEvidenceFiles {
		return nil, fmt.Errorf("%w: too many repair evidence files", errRepairEvidence)
	}

	refs := make([]operation.PublicEvidenceRef, 0, len(entries))
	for _, entry := range entries {
		ref, err := roundEvidenceRef(directory, entry)
		if err != nil {
			return nil, err
		}

		if ref.Kind == operation.PublicEvidencePatch && !isRetainedRejectedPatch(ref, attempts) {
			if err := workerprocess.RemoveFile(filepath.Join(directory, ref.Name)); err != nil {
				return nil, err
			}

			continue
		}

		refs = append(refs, ref)
	}

	return refs, nil
}

func roundEvidenceRef(directory string, entry os.DirEntry) (operation.PublicEvidenceRef, error) {
	round, _, found := strings.Cut(strings.TrimPrefix(entry.Name(), "round-"), "-")

	iteration, err := strconv.Atoi(round)
	if !strings.HasPrefix(entry.Name(), "round-") || !found || err != nil || !entry.Type().IsRegular() {
		return operation.PublicEvidenceRef{}, fmt.Errorf("%w: unexpected repair evidence file", errRepairEvidence)
	}

	kind, limit, safe := operation.PublicEvidenceLog, operation.MaxPublicEvidenceLogBytes, operation.PublicLogSafe

	switch filepath.Ext(entry.Name()) {
	case ".log":
	case ".patch":
		kind, limit, safe = operation.PublicEvidencePatch, operation.MaxSupplementalPatchBytes, operation.PublicPatchSafe
	default:
		return operation.PublicEvidenceRef{}, fmt.Errorf("%w: unexpected repair evidence extension", errRepairEvidence)
	}

	data, err := workerprocess.ReadFile(filepath.Join(directory, entry.Name()), int64(limit))
	if err != nil {
		return operation.PublicEvidenceRef{}, err
	}

	if !safe(data) {
		return operation.PublicEvidenceRef{}, fmt.Errorf("%w: repair evidence requires redaction", errRepairEvidence)
	}

	ref := operation.PublicEvidenceRef{
		Name: entry.Name(), Kind: kind, Iteration: iteration, Size: len(data), Digest: operation.PayloadDigest(data),
	}

	return ref, ref.Validate()
}

func isRetainedRejectedPatch(ref operation.PublicEvidenceRef, attempts []operation.RepairAttemptSummary) bool {
	for _, attempt := range attempts {
		if attempt.Iteration == ref.Iteration && attempt.Outcome == operation.RepairAttemptRejected && attempt.PatchDigest == ref.Digest {
			return true
		}
	}

	return false
}

func writeResultEnvelope(directory, githubOutput string, envelope operation.Envelope) error {
	if err := envelope.Validate(); err != nil {
		return err
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(filepath.Join(directory, "envelope.json"), data); err != nil {
		return err
	}

	outputs := repairEnvelopeOutputs(envelope)
	outputs["payload-digest"] = operation.PayloadDigest(data)

	return workerprocess.AppendGitHubOutputs(githubOutput, outputs)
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

func repairEnvelopeOutputs(envelope operation.Envelope) map[string]string {
	return map[string]string{
		"event-id": envelope.EventID, "outcome": string(envelope.Outcome),
		"run-attempt": strconv.Itoa(envelope.Run.Attempt),
	}
}
