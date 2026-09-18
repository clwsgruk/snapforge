package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
)

type classificationAssessment struct {
	ApplicationRevision string                 `json:"application_revision,omitempty"`
	InputExpired        bool                   `json:"analytics_input_expired,omitempty"`
	Source              assessmentSource       `json:"source"`
	Error               string                 `json:"error,omitempty"`
	PolicyRevision      string                 `json:"policy_revision,omitempty"`
	Classification      harness.Classification `json:"classification"`
	Signal              triage.Signal          `json:"signal"`
	Jobs                []triage.JobResult     `json:"jobs"`
	WorkflowPath        string                 `json:"workflow_path"`
}

func (s *Service) classifyFinding(ctx context.Context, input findingInput) (classificationAssessment, error) {
	var cached classificationAssessment

	reference, checkpointErr := s.store.ClassificationCheckpoint(ctx, assessmentKey(input), &cached)
	if checkpointErr == nil {
		return cached, s.finishAssessment(ctx, cached, reference)
	}

	if !errors.Is(checkpointErr, state.ErrNoDocument) {
		return cached, checkpointErr
	}

	observation := map[string]any{}

	readDocumentErr := s.store.ReadDocument(ctx, input.ObservationRef, &observation)
	if readDocumentErr != nil {
		return classificationAssessment{}, readDocumentErr
	}

	var jobs []triage.JobEvidence

	complete := false
	workflowPath := ""
	source := assessmentSource{
		Repository:     input.Finding.Repository,
		RunID:          input.RunID,
		RunAttempt:     input.RunAttempt,
		HeadSHA:        input.HeadSHA,
		ObservationRef: input.ObservationRef,
		ExecutionID:    input.ExecutionID,
	}

	for _, run := range objectList(observation["failed_runs"]) {
		if integer64(run["id"]) != input.RunID || integer(run["run_attempt"]) != input.RunAttempt || text(run["head_sha"]) != input.HeadSHA {
			continue
		}

		workflowPath = text(run["path"])
		source.CompletedAt = text(run["updated_at"])
		details, _ := run["details"].(map[string]any)
		complete, _ = details["evidence_complete"].(bool)
		source.Complete = complete

		payload, err := json.Marshal(details["job_evidence"])
		if err != nil {
			return classificationAssessment{}, fmt.Errorf("encode job evidence: %w", err)
		}

		unmarshalErr := json.Unmarshal(payload, &jobs)
		if unmarshalErr != nil {
			return classificationAssessment{}, fmt.Errorf("decode job evidence: %w", unmarshalErr)
		}

		break
	}

	signal, results, err := s.triage.ClassifyJobs(ctx, triage.Input{
		Finding:      input.Finding,
		BaseSHA:      input.HeadSHA,
		WorkflowPath: workflowPath,
	}, jobs, complete)
	if err != nil {
		failed := classificationAssessment{
			Source:              source,
			ApplicationRevision: applicationRevision(),
			PolicyRevision:      triage.PolicyRevision,
			Classification:      classificationRecord(input, triage.Signal{}),
			Jobs:                results,
			WorkflowPath:        workflowPath,
			Error:               err.Error(),
		}
		if len(results) == 0 {
			for _, job := range jobs {
				failed.Jobs = append(failed.Jobs, triage.JobResult{Job: job})
			}
		}

		return classificationAssessment{}, errors.Join(err, s.recordAssessment(ctx, failed, "", "live"))
	}

	assessment := classificationAssessment{
		Source:              source,
		ApplicationRevision: applicationRevision(),
		PolicyRevision:      triage.PolicyRevision,
		Classification:      classificationRecord(input, signal),
		Signal:              signal,
		Jobs:                results,
		WorkflowPath:        workflowPath,
	}

	reference, err = s.store.SaveClassificationCheckpoint(ctx, assessmentKey(input), assessment, &assessment)
	if err != nil {
		return classificationAssessment{}, err
	}

	return assessment, s.finishAssessment(ctx, assessment, reference)
}

func (s *Service) finishAssessment(ctx context.Context, a classificationAssessment, reference string) error {
	addClassificationErr := s.store.AddClassification(ctx, a.Classification)
	if addClassificationErr != nil {
		return addClassificationErr
	}

	return s.recordAssessment(ctx, a, reference, "live")
}
