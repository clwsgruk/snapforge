package action

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/notification"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func notify(ctx context.Context, github GitHub, request Request, action databranch.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.IssueNumber <= 0 ||
		(action.Effect.IssueKind != "issue" && action.Effect.IssueKind != "pull-request") {
		return result(request, operation.OutcomePolicyRefused, "policy refused: FYI requires a bound issue or pull request", false), nil
	}

	candidate := notification.Candidate{
		Repository: action.Repository, Number: action.Effect.IssueNumber, Kind: action.Effect.IssueKind,
	}

	eligible, err := notification.Eligible(ctx, github, candidate, request.OccurredAt)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("apply guarded FYI: %w", err)
	}

	if !eligible {
		return result(request, operation.OutcomePolicyRefused, "FYI skipped after checking the open conversation, cooldown and operator participation", false), nil
	}

	endpoint := fmt.Sprintf("repos/%s/issues/%d/comments", candidate.Repository, candidate.Number)
	if err := github.Do(ctx, "POST", endpoint, map[string]string{"body": candidate.FYIBody()}); err != nil {
		return operation.Envelope{}, fmt.Errorf("write FYI comment: %w", err)
	}

	return withReceipt(request, operation.OutcomeCompleted, "FYI comment posted after cooldown and participation checks", commentReceipt(action)), nil
}

func commentReceipt(action databranch.PendingAction) operation.EffectReceipt {
	kind := "issues"
	if action.Effect.IssueKind == "pull-request" {
		kind = "pull"
	}

	return operation.EffectReceipt{
		Effect: operation.EffectComment, Repository: action.Repository, Number: action.Effect.IssueNumber,
		URL: fmt.Sprintf("https://github.com/%s/%s/%d", action.Repository, kind, action.Effect.IssueNumber),
	}
}
