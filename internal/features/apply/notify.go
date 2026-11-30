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

	posted, err := notifier.Notify(ctx, notification.Candidate{
		Repository: action.Repository, Number: action.Effect.IssueNumber, Kind: action.Effect.IssueKind,
	})
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("apply guarded FYI: %w", err)
	}

	if !posted {
		return result(request, operation.OutcomePolicyRefused,
			"policy refused: FYI cooldown or clwsgruk participation guard already applies", false), nil
	}

	return result(request, operation.OutcomeCompleted, "FYI comment posted after cooldown and participation checks", false), nil
}
