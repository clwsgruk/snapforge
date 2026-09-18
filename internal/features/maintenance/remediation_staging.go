package maintenance

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// stageRemediationAttempt journals the validated branch and its action event as
// one durable step. Admission and retry options remain inside this phase.
func (s *Service) stageRemediationAttempt(ctx dbos.Context, input remediation.StageInput, patch artifact.Record, executionID string, attempt int) (remediation.StageResult, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (remediation.StageResult, error) {
		if !s.currentConfig().WritesEnabled {
			return remediation.StageResult{}, errWritesDisabled
		}

		result, err := s.stageValidatedPatch(stepContext, input, patch)
		if err != nil {
			return remediation.StageResult{}, err
		}

		_, err = s.store.AppendActionEvent(stepContext, state.ActionEvent{
			EventKey:      "pushed-branch:" + executionID + fmt.Sprintf(":%d", attempt),
			Action:        "pushed-branch",
			ActorType:     state.ActionActorSnapforge,
			ActorIdentity: "Snapforge",
			ExecutionID:   executionID,
			Repository:    input.Repository,
			Branch:        result.Branch,
			CommitSHA:     result.CommitSHA,
			ExternalURL:   "https://github.com/" + result.Repository + "/commit/" + result.CommitSHA,
			ExternalLabel: "View commit",
		})

		return result, err
	}, dbos.WithStepName(fmt.Sprintf("stage-remediation-%d", attempt)), dbos.WithStepMaxRetries(2))
}
