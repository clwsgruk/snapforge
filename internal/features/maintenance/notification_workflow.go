package maintenance

import (
	"context"
	"errors"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/notification"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func (s *Service) delegateNotification(ctx dbos.Context, input findingInput) (findingResult, error) {
	attributes, err := execution.Attributes(input.Finding.Repository, "github-fyi", input.Finding.ID)
	if err != nil {
		return findingResult{}, err
	}

	handle, err := dbos.RunWorkflow(ctx, s.notifyWorkflow, input,
		dbos.WithWorkflowID(notificationExecutionID(input.Finding.ID, s.currentConfig().WritesEnabled, input.Finding.LastSeenAt)), dbos.WithWorkflowAttributes(attributes),
		dbos.WithQueue(s.mutationQ), dbos.WithQueuePartitionKey(input.Finding.Repository))
	if err != nil {
		return findingResult{}, err
	}

	_, getResultErr := handle.GetResult()
	if getResultErr != nil {
		return findingResult{}, getResultErr
	}

	return findingResult{FindingID: input.Finding.ID, Outcome: "notification-checked"}, nil
}

func notificationExecutionID(findingID string, writesEnabled bool, observedAt time.Time) string {
	return "notify:" + safe(findingID) + ":" + notificationExecutionSuffix(writesEnabled, observedAt)
}

func notificationFindingExecutionID(findingID string, writesEnabled bool, observedAt time.Time) string {
	return "finding:" + safe(findingID) + ":notify:" + notificationExecutionSuffix(writesEnabled, observedAt)
}

func notificationExecutionSuffix(writesEnabled bool, observedAt time.Time) string {
	mode := "observe"
	if writesEnabled {
		mode = "writes"
	}

	return mode + ":" + observedAt.UTC().Format("20060102T150405.000000000Z")
}

func (s *Service) notifyWorkflow(ctx dbos.Context, input findingInput) (bool, error) {
	config := s.currentConfig()
	if !config.WritesEnabled {
		return false, nil
	}

	notifier, err := notification.New(s.gateway, config.NotificationUser)
	if err != nil {
		return false, err
	}

	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return false, err
	}

	written, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		if !s.currentConfig().WritesEnabled {
			return false, nil
		}

		dedupe := "github-fyi:" + input.Finding.ID

		prior, err := s.store.HasPriorSuccess(stepContext, dedupe)
		if err != nil || prior {
			return false, err
		}

		written, err := notifier.Notify(stepContext, notification.Candidate{
			Repository: input.Finding.Repository, Number: input.Number, Kind: input.NotificationKind,
		})

		status := "succeeded"
		if !written && err == nil {
			status = "not-needed"
		} else if err != nil {
			status = "failed"
		}

		_, auditErr := s.store.AppendAudit(stepContext, map[string]any{
			"repo": input.Finding.Repository, "action": "github-fyi",
			"mode": "write-actions", "status": status, "dedupe_key": dedupe, "url": input.Finding.SourceURL, "reason": errorText(err),
		})

		return written, errors.Join(err, auditErr)
	}, dbos.WithStepName("participation-aware-fyi"), dbos.WithStepMaxRetries(2))
	if err != nil || !written {
		return written, err
	}

	_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (int64, error) {
		return s.store.AppendActionEvent(stepContext, state.ActionEvent{
			EventKey: "commented:" + workflowID, Action: "commented", ActorType: state.ActionActorSnapforge,
			ActorIdentity: "Snapforge", ExecutionID: workflowID, Repository: input.Finding.Repository,
			ExternalURL: input.Finding.SourceURL, ExternalLabel: "View on GitHub",
		})
	}, dbos.WithStepName("record-commented-event"))

	return written, err
}

func (s *Service) createBlockedNotification(ctx context.Context, workflowID string, input findingInput, classification harness.Classification) (harness.ActionItem, error) {
	binding, nonce, err := actionIdentity(classification)
	if err != nil {
		return harness.ActionItem{}, err
	}

	item := harness.ActionItem{
		ID: "blocked:" + classification.ID, Kind: "blocked-failure", Repository: input.Finding.Repository,
		FindingID: input.Finding.ID, ExecutionID: workflowID, Title: "Action required: " + input.Finding.Summary, Summary: classification.Summary,
		State: harness.ActionPending, BindingHash: binding, Nonce: nonce, CreatedAt: time.Now().UTC(),
	}

	return item, s.store.CreateActionItem(ctx, item)
}
