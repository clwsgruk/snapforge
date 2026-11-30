package apply

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func rerun(ctx context.Context, github GitHub, request Request, action snapshot.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.Run == nil || action.Effect.Run.Attempt != 1 || action.Effect.HeadSHA == "" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: rerun requires the original failed attempt and head", false), nil
	}

	run := *action.Effect.Run

	rerunResult, err := recovery.New(github).RerunWorkflow(ctx, recovery.RerunInput{
		Repository: run.Repository, RunID: run.ID, RunAttempt: run.Attempt, HeadSHA: action.Effect.HeadSHA,
	})
	if err != nil {
		if recovery.IsPolicyError(err) {
			return result(request, operation.OutcomePolicyRefused, "policy refused: live rerun attempt or head guard failed", false), nil
		}

		return operation.Envelope{}, fmt.Errorf("apply guarded rerun: %w", err)
	}

	if !rerunResult.Requested {
		outcome := operation.OutcomeAlreadyApplied
		reason := "rerun was already requested; GitHub exposes a later attempt"

		if rerunResult.CurrentAttempt <= run.Attempt {
			outcome = operation.OutcomePolicyRefused
			reason = "policy refused: live run is not eligible for rerun"
		}

		return result(request, outcome, reason, false), nil
	}

	return result(request, operation.OutcomeCompleted, "rerun requested for the bound first attempt", false), nil
}

func cancel(ctx context.Context, github GitHub, request Request, action snapshot.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.Run == nil || action.Effect.HeadSHA == "" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: cancellation requires a bound run and head", false), nil
	}

	run := *action.Effect.Run
	path := fmt.Sprintf("repos/%s/actions/runs/%d", run.Repository, run.ID)

	var current struct {
		Attempt int    `json:"run_attempt"`
		HeadSHA string `json:"head_sha"`
		Status  string `json:"status"`
	}
	if err := github.Get(ctx, path, &current); err != nil {
		return operation.Envelope{}, fmt.Errorf("revalidate cancellation target: %w", err)
	}

	if current.Attempt != run.Attempt || current.HeadSHA != action.Effect.HeadSHA {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live cancellation attempt or head changed", false), nil
	}

	if current.Status == "completed" {
		return result(request, operation.OutcomeAlreadyApplied, "workflow run is already complete; cancellation is unnecessary", false), nil
	}

	if current.Status != "queued" && current.Status != "in_progress" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live run is not cancellable", false), nil
	}

	if err := github.Do(ctx, "POST", path+"/cancel", nil); err != nil {
		return operation.Envelope{}, fmt.Errorf("cancel bound workflow run: %w", err)
	}

	return result(request, operation.OutcomeCompleted, "cancellation requested for the bound workflow run", false), nil
}
