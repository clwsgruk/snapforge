package apply

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/notification"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func notify(ctx context.Context, github GitHub, request Request, action snapshot.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.IssueNumber <= 0 ||
		(action.Effect.IssueKind != "issue" && action.Effect.IssueKind != "pull-request") {
		return result(request, operation.OutcomePolicyRefused, "policy refused: FYI requires a bound issue or pull request", false), nil
	}

	notifier, err := notification.New(github, "clwsgruk")
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("create FYI notifier: %w", err)
	}

	automatic := operation.UsesAutomaticEffectNamespace(request.OperationID)

	posted, err := notifier.Notify(ctx, notification.Candidate{
		Repository: action.Repository, Number: action.Effect.IssueNumber, Kind: action.Effect.IssueKind, RequireOpen: automatic,
	})
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("apply guarded FYI: %w", err)
	}

	if !posted {
		reason := "policy refused: FYI cooldown or clwsgruk participation guard already applies"
		if automatic {
			reason = "policy refused: live FYI eligibility, cooldown or clwsgruk participation check did not pass"
		}

		return result(request, operation.OutcomePolicyRefused, reason, false), nil
	}

	return withReceipt(request, operation.OutcomeCompleted, "FYI comment posted after cooldown and participation checks", commentReceipt(action)), nil
}

func commentReceipt(action snapshot.PendingAction) operation.EffectReceipt {
	kind := "issues"
	if action.Effect.IssueKind == "pull-request" {
		kind = "pull"
	}

	return operation.EffectReceipt{
		Effect: operation.EffectComment, Repository: action.Repository, Number: action.Effect.IssueNumber,
		URL: fmt.Sprintf("https://github.com/%s/%s/%d", action.Repository, kind, action.Effect.IssueNumber),
	}
}
