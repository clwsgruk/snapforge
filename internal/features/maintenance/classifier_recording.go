package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/triage"
)

var errMissingAssessmentTimestamp = errors.New("assessment has no recorded timestamp")

// assessmentSource is captured from the exact observation, never a current finding.
type assessmentSource struct {
	Repository     string `json:"repository"`
	RunID          int64  `json:"run_id"`
	RunAttempt     int    `json:"run_attempt"`
	HeadSHA        string `json:"head_sha"`
	ObservationRef string `json:"observation_ref"`
	CompletedAt    string `json:"completed_at"`
	Complete       bool   `json:"complete"`
	ExecutionID    string `json:"execution_id"`
}

func (s *Service) recordAssessment(ctx context.Context, assessment classificationAssessment, reference, origin string) error {
	evaluations, err := assessmentEvaluations(assessment, reference, origin)
	if err != nil {
		return fmt.Errorf("adapt classifier assessment: %w", err)
	}

	return s.store.RecordClassifierEvaluations(ctx, evaluations)
}

func assessmentEvaluations(assessment classificationAssessment, reference, origin string) ([]classifierstats.Evaluation, error) {
	if assessment.Classification.CreatedAt.IsZero() {
		return nil, errMissingAssessmentTimestamp
	}

	evaluations := make([]classifierstats.Evaluation, 0, len(assessment.Jobs))
	for index, result := range assessment.Jobs {
		evaluation, err := jobEvaluation(assessment, result, index)
		if err != nil {
			return nil, fmt.Errorf("adapt job %q: %w", result.Job.ID, err)
		}

		evaluation.Origin = origin
		evaluation.EvidenceRef = reference
		evaluation.ID = evaluationIdentity(evaluation)
		evaluations = append(evaluations, evaluation)
	}

	return evaluations, nil
}

func jobEvaluation(assessment classificationAssessment, result triage.JobResult, index int) (classifierstats.Evaluation, error) {
	input, err := json.Marshal(result.Job)
	if err != nil {
		return classifierstats.Evaluation{}, fmt.Errorf("encode input: %w", err)
	}

	redactedInput, redacted, err := classifierstats.RedactJSON(input)
	if err != nil {
		return classifierstats.Evaluation{}, fmt.Errorf("redact input: %w", err)
	}

	jobDecision, err := redactedDecision(result.Selected)
	if err != nil {
		return classifierstats.Evaluation{}, err
	}

	runDecision, err := redactedDecision(assessment.Signal)
	if err != nil {
		return classifierstats.Evaluation{}, err
	}

	policy := assessment.PolicyRevision
	if policy == "" {
		policy = "legacy-unknown"
	}

	reasons := triage.IncompleteReasons(result.Job, assessment.Source.Complete)

	evaluation := classifierstats.Evaluation{
		Attempt:             recordedAttempt(assessment, result.Job, index),
		PolicyRevision:      policy,
		ApplicationRevision: assessment.ApplicationRevision,
		EvidenceVersion:     result.Job.EvidenceVersion,
		Digest:              assessmentInputDigest(assessment, input),
		Profile:             assessmentProfile(result.Matches),
		RecordedAt:          assessment.Classification.CreatedAt.UTC().Format(time.RFC3339Nano),
		ExecutionID:         assessment.Source.ExecutionID,
		Complete:            len(reasons) == 0,
		IncompleteReasons:   reasons,
		ExcludedReason:      result.ExcludedReason,
		Status:              "ok",
		JobDecision:         jobDecision,
		RunDecision:         runDecision,
		Input:               redactedInput,
		Redacted:            redacted,
		Matches:             []classifierstats.Match{},
	}
	if evaluation.ApplicationRevision == "" {
		evaluation.ApplicationRevision = "legacy-unknown"
	}

	if assessment.InputExpired {
		evaluation.Input = nil
		evaluation.InputExpired = true
		evaluation.Complete = false
		evaluation.IncompleteReasons = append(evaluation.IncompleteReasons, "input-expired-before-migration")
	}

	if assessment.Error != "" {
		evaluation.Status = "error"
		evaluation.Error = classifierstats.Redact(assessment.Error)

		return evaluation, nil
	}

	evaluation.Matches, err = recordedMatches(result.Matches)

	return evaluation, err
}

func redactedDecision(decision triage.Signal) (json.RawMessage, error) {
	encoded, err := json.Marshal(decision)
	if err != nil {
		return nil, fmt.Errorf("encode decision: %w", err)
	}

	redacted, _, err := classifierstats.RedactJSON(encoded)
	if err != nil {
		return nil, fmt.Errorf("redact decision: %w", err)
	}

	return redacted, nil
}

func assessmentInputDigest(assessment classificationAssessment, input []byte) string {
	context := fmt.Sprintf("%s\x00%s\x00%t\x00",
		assessment.Source.HeadSHA, assessment.WorkflowPath, assessment.Source.Complete)

	return digest(append([]byte(context), input...))
}
