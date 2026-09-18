package maintenance

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/recovery"
)

const githubRunDetailTimeout = 5 * time.Second

// Execution returns one durable workflow with its safe step projection and,
// for recovery executions, the latest available GitHub Actions run state.
func (s *Service) Execution(id string) (execution.Detail, error) {
	detail, err := s.engine.Detail(id)
	if err != nil {
		return execution.Detail{}, err
	}

	if detail.Kind != "automatic-rerun" || detail.FindingID == "" {
		return detail, nil
	}

	ctx, cancel := context.WithTimeout(s.engine.Context(), githubRunDetailTimeout)
	defer cancel()

	detail.GitHubRun = s.githubRunDetail(ctx, detail)

	return detail, nil
}

func (s *Service) githubRunDetail(ctx context.Context, detail execution.Detail) *execution.GitHubRun {
	finding, err := s.store.Finding(ctx, detail.FindingID)
	if err != nil {
		s.logger.Debug("could not load finding for GitHub run detail", "finding_id", detail.FindingID, "error", err)

		return nil
	}

	run := &execution.GitHubRun{URL: finding.SourceURL}
	attachRerunResult(run, detail.Steps)

	if run.ID <= 0 || run.TriggeringAttempt <= 0 {
		observation := map[string]any{}

		readDocumentErr := s.store.ReadDocument(ctx, finding.ObservationRef, &observation)
		if readDocumentErr != nil {
			s.logger.Debug("could not load observation for GitHub run detail", "finding_id", detail.FindingID, "error", readDocumentErr)

			return run
		}

		input, err := hydrateRunCoordinates(findingInput{Finding: finding, ObservationRef: finding.ObservationRef}, observation)
		if err != nil {
			s.logger.Debug("could not recover coordinates for GitHub run detail", "finding_id", detail.FindingID, "error", err)

			return run
		}

		run.ID = input.RunID

		run.TriggeringAttempt = input.RunAttempt
		if run.CurrentAttempt <= 0 {
			run.CurrentAttempt = input.RunAttempt
		}
	}

	run.RerunCount = max(run.CurrentAttempt-1, 0)

	var current struct {
		ID         int64     `json:"id"`
		Name       string    `json:"name"`
		HTMLURL    string    `json:"html_url"`
		RunAttempt int       `json:"run_attempt"`
		Status     string    `json:"status"`
		Conclusion string    `json:"conclusion"`
		UpdatedAt  time.Time `json:"updated_at"`
	}

	getErr := s.gateway.Get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d", finding.Repository, run.ID), &current)
	if getErr != nil {
		s.logger.Debug("could not refresh GitHub run detail", "run_id", run.ID, "error", getErr)

		return run
	}

	run.Name = current.Name
	if current.ID > 0 {
		run.ID = current.ID
	}

	if current.HTMLURL != "" {
		run.URL = current.HTMLURL
	}

	if current.RunAttempt > 0 {
		run.CurrentAttempt = current.RunAttempt
		run.RerunCount = max(current.RunAttempt-1, 0)
	}

	run.Status = current.Status
	run.Conclusion = current.Conclusion
	run.UpdatedAt = current.UpdatedAt
	run.RefreshedAt = time.Now().UTC()

	return run
}

func attachRerunResult(run *execution.GitHubRun, steps []execution.StepProjection) {
	for _, step := range steps {
		if step.Name != "rerun-failed-jobs" && step.Name != "rerun-github-workflow" {
			continue
		}

		var result recovery.RerunResult
		if len(step.Output) == 0 || json.Unmarshal(step.Output, &result) != nil {
			continue
		}

		run.Requested = &result.Requested
		if result.RunID > 0 {
			run.ID = result.RunID
		}

		if result.RunURL != "" {
			run.URL = result.RunURL
		}

		if result.TriggeringAttempt > 0 {
			run.TriggeringAttempt = result.TriggeringAttempt
		}

		if result.CurrentAttempt > 0 {
			run.CurrentAttempt = result.CurrentAttempt
			run.RerunCount = max(result.CurrentAttempt-1, 0)
		}

		if result.Requested {
			run.RequestedAttempt = result.CurrentAttempt + 1
		}

		return
	}
}
