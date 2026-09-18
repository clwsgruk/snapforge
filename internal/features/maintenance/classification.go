package maintenance

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
)

type classificationAssessment struct {
	PolicyRevision string                 `json:"policy_revision,omitempty"`
	Classification harness.Classification `json:"classification"`
	Signal         triage.Signal          `json:"signal"`
	Jobs           []triage.JobResult     `json:"jobs"`
	WorkflowPath   string                 `json:"workflow_path"`
}

func (s *Service) classifyFinding(ctx context.Context, input findingInput) (classificationAssessment, error) {
	observation := map[string]any{}
	if err := s.store.ReadDocument(ctx, input.ObservationRef, &observation); err != nil {
		return classificationAssessment{}, err
	}

	var jobs []triage.JobEvidence
	complete := false
	workflowPath := ""

	for _, run := range objectList(observation["failed_runs"]) {
		if integer64(run["id"]) != input.RunID || integer(run["run_attempt"]) != input.RunAttempt || text(run["head_sha"]) != input.HeadSHA {
			continue
		}

		workflowPath = text(run["path"])
		details, _ := run["details"].(map[string]any)
		complete, _ = details["evidence_complete"].(bool)
		payload, err := json.Marshal(details["job_evidence"])
		if err != nil {
			return classificationAssessment{}, fmt.Errorf("encode job evidence: %w", err)
		}

		if err := json.Unmarshal(payload, &jobs); err != nil {
			return classificationAssessment{}, fmt.Errorf("decode job evidence: %w", err)
		}

		break
	}

	signal, results, err := s.triage.ClassifyJobs(ctx, triage.Input{
		Finding:      input.Finding,
		BaseSHA:      input.HeadSHA,
		WorkflowPath: workflowPath,
	}, jobs, complete)
	if err != nil {
		return classificationAssessment{}, err
	}

	assessment := classificationAssessment{
		PolicyRevision: triage.PolicyRevision,
		Classification: classificationRecord(input, signal),
		Signal:         signal,
		Jobs:           results,
		WorkflowPath:   workflowPath,
	}
	// Keep per-job selections and every matched rule, not just the run-level winner.
	if _, err := s.store.CreateDocument(ctx, "classification-evidence", assessment.Classification.ID, assessment); err != nil {
		return classificationAssessment{}, err
	}

	return assessment, s.store.AddClassification(ctx, assessment.Classification)
}
