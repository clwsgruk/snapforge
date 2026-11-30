package collection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// ErrClassificationSourceChanged means the exact reserved evidence is no
// longer available or has changed since the observation.
var ErrClassificationSourceChanged = errors.New("classification source does not match the observed failed attempt")

func classificationSources(result RepositoryResult) ([]operation.ClassificationSource, error) {
	var sources []operation.ClassificationSource

	for _, assessment := range result.Assessments {
		if !assessment.AgentRequired {
			continue
		}

		index := slices.IndexFunc(result.Findings, func(finding harness.Finding) bool {
			return finding.ID == assessment.Classification.FindingID
		})
		if index < 0 {
			return nil, ErrClassificationSourceChanged
		}

		finding := result.Findings[index]

		run, details, err := findingRun(finding, result.Observation)
		if err != nil {
			return nil, err
		}

		jobs, err := snapshot.DecodeJobEvidence(details["job_evidence"])
		if err != nil {
			return nil, fmt.Errorf("decode classification evidence: %w", err)
		}

		complete, _ := details["evidence_complete"].(bool)
		source := operation.ClassificationSource{
			FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: finding.LastSeenAt,
			AssessmentID: assessment.Classification.ID, PolicyRevision: assessment.PolicyRevision,
			RunID: run.ID, RunAttempt: run.Attempt, WorkflowPath: run.Path, HeadSHA: run.HeadSHA,
			EvidenceDigest: classificationEvidenceDigest(jobs),
		}

		eligibleJob := slices.ContainsFunc(jobs, func(job snapshot.JobEvidence) bool {
			return job.Conclusion != "cancelled" && job.Complete && !job.OmittedDiagnostics
		})
		if complete && eligibleJob && source.Validate() == nil && source.MatchesFinding(finding) &&
			source.MatchesAssessment(result.Repository, assessment.Classification) {
			sources = append(sources, source)
		}
	}

	return sources, nil
}

func classificationEvidenceDigest(jobs []snapshot.JobEvidence) string {
	ordered := slices.Clone(jobs)
	slices.SortFunc(ordered, func(left, right snapshot.JobEvidence) int {
		return strings.Compare(left.ID, right.ID)
	})

	// JobEvidence contains only strings, booleans and bounded integers.
	encoded, _ := json.Marshal(ordered)
	sum := sha256.Sum256(encoded)

	return "sha256:" + hex.EncodeToString(sum[:])
}

// ClassificationEvidence reacquires a reserved failed attempt without storing
// job content. Only a complete, byte-equivalent redacted evidence set can be
// given to the agent. The latest run must still identify the observed attempt.
func (s *Service) ClassificationEvidence(ctx context.Context, finding harness.Finding, source operation.ClassificationSource) (triage.AssessmentInput, error) {
	if err := s.VerifyClassificationRun(ctx, finding, source); err != nil {
		return triage.AssessmentInput{}, err
	}

	var acquisitionErrors []any

	details := s.failedDetail(ctx, map[string]any{
		"repo": finding.Repository, "id": source.RunID, "run_attempt": source.RunAttempt,
	}, batchOptions(Options{}), source.ObservedAt.UTC().Format(time.RFC3339), &acquisitionErrors)

	redacted, err := redactObservation(details)
	if err != nil {
		return triage.AssessmentInput{}, err
	}

	jobs, err := snapshot.DecodeJobEvidence(redacted["job_evidence"])
	if err != nil {
		return triage.AssessmentInput{}, err
	}

	complete, _ := redacted["evidence_complete"].(bool)
	if !complete || len(acquisitionErrors) != 0 || classificationEvidenceDigest(jobs) != source.EvidenceDigest {
		return triage.AssessmentInput{}, ErrClassificationSourceChanged
	}

	return triage.AssessmentInput{
		Finding: finding, ObservationRef: source.ObservationRef, BaseSHA: source.HeadSHA, WorkflowPath: source.WorkflowPath,
		Jobs: assessmentJobs(jobs), Complete: complete, AssessedAt: source.ObservedAt,
	}, nil
}

// VerifyClassificationRun independently checks the latest live run binding.
// It is safe to call before collecting evidence and again after provider work.
func (s *Service) VerifyClassificationRun(ctx context.Context, finding harness.Finding, source operation.ClassificationSource) error {
	if source.Validate() != nil || !operation.ValidRepository(finding.Repository) || !source.MatchesFinding(finding) {
		return ErrClassificationSourceChanged
	}

	var run observation.WorkflowRun

	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d", finding.Repository, source.RunID)
	if err := s.github.Get(ctx, endpoint, &run); err != nil {
		return err
	}

	run.Repository = finding.Repository
	if !source.MatchesRun(finding.Repository, run) || run.Status != "completed" ||
		(run.Conclusion != "failure" && run.Conclusion != "timed_out" && run.Conclusion != "startup_failure" && run.Conclusion != "cancelled") {
		return ErrClassificationSourceChanged
	}

	return nil
}
