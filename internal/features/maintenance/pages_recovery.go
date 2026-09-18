package maintenance

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var blockingDeployment = regexp.MustCompile(`(?i)due to in progress deployment\. Please cancel ([a-z0-9_-]+) first or wait`)

func (s *Service) recoverPages(ctx dbos.Context, input findingInput, assessment classificationAssessment, classification harness.Classification) (findingResult, error) {
	check := recovery.PagesInput{Run: recovery.RerunInput{Repository: input.Finding.Repository, RunID: input.RunID, RunAttempt: input.RunAttempt, HeadSHA: input.HeadSHA}, DeploymentID: input.HeadSHA}
	conflictingIDs := false

	for _, job := range assessment.Jobs {
		for _, line := range pagesRecoveryEvidence(job) {
			if match := blockingDeployment.FindStringSubmatch(line); len(match) == 2 {
				conflictingIDs = conflictingIDs || (check.Conflict && check.DeploymentID != match[1])
				check.DeploymentID, check.Conflict = match[1], true
			}
		}
	}

	if conflictingIDs {
		check.DeploymentID = ""
	}

	interval := s.currentConfig().PagesPollInterval
	if interval <= 0 {
		interval = time.Minute
	}

	result := recovery.PagesResult{Action: "review", Summary: "Pages remained busy after five status checks. Inspect the deployment before another rerun; no deployment was cancelled."}

	for index := 0; index < 5; index++ {
		if !s.currentConfig().WritesEnabled {
			return findingResult{FindingID: input.Finding.ID, Outcome: "recovery-disabled"}, nil
		}

		checked, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (recovery.PagesResult, error) {
			value, err := s.rerunner.CheckPages(stepContext, check)
			if err != nil {
				// A failed read is review evidence, not permission to rerun.
				value.Action, value.Summary = "review", "Unable to verify Pages deployment state: "+err.Error()
			}

			return value, nil
		}, dbos.WithStepName(fmt.Sprintf("check-pages-deployment-%d", index+1)))
		if err != nil {
			return findingResult{}, err
		}

		switch checked.Action {
		case "resolved":
			return findingResult{FindingID: input.Finding.ID, Disposition: "transient", Outcome: "pages-already-resolved"}, nil
		case "retry":
			return s.delegateRerun(ctx, input, classification, false)
		case "wait":
			if index < 4 {
				_, sleepErr := dbos.Sleep(ctx, interval)
				if sleepErr != nil {
					return findingResult{}, sleepErr
				}
			}
		default:
			result = checked
		}

		if checked.Action != "wait" {
			break
		}
	}

	return s.pagesReview(ctx, input, classification, result.Summary)
}

func (s *Service) pagesReview(ctx dbos.Context, input findingInput, classification harness.Classification, summary string) (findingResult, error) {
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return findingResult{}, err
	}

	classification.ID += ":pages-state"
	classification.ClassifierID, classification.Disposition, classification.Confidence = "github-pages-state", harness.Blocked, 1
	classification.Summary, classification.CreatedAt = summary, time.Now().UTC()
	_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (harness.ActionItem, error) {
		addClassificationErr := s.store.AddClassification(stepContext, classification)
		if addClassificationErr != nil {
			return harness.ActionItem{}, addClassificationErr
		}

		return s.createBlockedNotification(stepContext, workflowID, input, classification)
	}, dbos.WithStepName("queue-pages-review"))

	return findingResult{FindingID: input.Finding.ID, Disposition: "blocked", Outcome: "pages-review-required"}, err
}

// pagesRecoveryEvidence also accepts old journals that retained the expanded log.
// New journals carry only matched evidence, including the Pages deployment ID.
func pagesRecoveryEvidence(job triage.JobResult) []string {
	lines := append([]string(nil), job.Job.Lines...)
	for _, match := range job.Matches {
		lines = append(lines, match.Evidence...)
	}

	return lines
}
