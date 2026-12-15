package scan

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

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

// ErrClassificationSourceChanged means the exact reserved evidence is no
// longer available or has changed since the observation.
var ErrClassificationSourceChanged = errors.New("classification source does not match the observed failed attempt")

func (run failedRun) classificationSource(finding observation.Finding, assessment triage.Assessment) (operation.ClassificationSource, bool) {
	if !assessment.AgentRequired || !run.Details.Complete || !slices.ContainsFunc(run.Details.Jobs, func(job databranch.JobEvidence) bool {
		return job.Conclusion != "cancelled" && job.Complete && !job.OmittedDiagnostics
	}) {
		return operation.ClassificationSource{}, false
	}

	source := operation.ClassificationSource{
		FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: finding.LastSeenAt,
		AssessmentID: assessment.Classification.ID, PolicyRevision: assessment.PolicyRevision,
		RunID: run.ID, RunAttempt: run.Attempt, WorkflowPath: run.Path, HeadSHA: run.HeadSHA,
		EvidenceDigest: classificationEvidenceDigest(run.Details.Jobs),
	}

	return source, source.Validate() == nil && source.MatchesFinding(finding) &&
		source.MatchesAssessment(finding.Repository, assessment.Classification)
}

func classificationEvidenceDigest(jobs []databranch.JobEvidence) string {
	ordered := slices.Clone(jobs)
	slices.SortFunc(ordered, func(left, right databranch.JobEvidence) int {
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
func (s *Service) ClassificationEvidence(ctx context.Context, finding observation.Finding, source operation.ClassificationSource) (triage.AssessmentInput, error) {
	if err := s.VerifyClassificationRun(ctx, finding, source); err != nil {
		return triage.AssessmentInput{}, err
	}

	var acquisitionErrors []any

	details := s.failedDetail(ctx, map[string]any{
		"repo": finding.Repository, "id": source.RunID, "run_attempt": source.RunAttempt,
	}, (Options{}).withDefaults(), source.ObservedAt.UTC().Format(time.RFC3339), &acquisitionErrors)

	redacted, err := redactObservation(details)
	if err != nil {
		return triage.AssessmentInput{}, err
	}

	jobs, err := databranch.DecodeJobEvidence(redacted["job_evidence"])
	if err != nil {
		return triage.AssessmentInput{}, err
	}

	complete, _ := redacted["evidence_complete"].(bool)
	if !complete || len(acquisitionErrors) != 0 || classificationEvidenceDigest(jobs) != source.EvidenceDigest {
		return triage.AssessmentInput{}, ErrClassificationSourceChanged
	}

	return triage.AssessmentInput{
		Finding: finding, ObservationRef: source.ObservationRef, BaseSHA: source.HeadSHA, WorkflowPath: source.WorkflowPath,
		RunAttempt: source.RunAttempt, Jobs: assessmentJobs(jobs), Complete: complete, AssessedAt: source.ObservedAt,
	}, nil
}

// VerifyClassificationRun independently checks the latest live run binding.
// It is safe to call before collecting evidence and again after provider work.
func (s *Service) VerifyClassificationRun(ctx context.Context, finding observation.Finding, source operation.ClassificationSource) error {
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
