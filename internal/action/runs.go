package action

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func rerun(ctx context.Context, github GitHub, request Request, action databranch.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.Run == nil || action.Effect.Run.Attempt < 1 || action.Effect.HeadSHA == "" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: rerun requires a bound failed attempt and head", false), nil
	}

	run := *action.Effect.Run

	if run.Repository == "" || run.ID <= 0 {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live rerun attempt or head guard failed", false), nil
	}

	current, err := readTargetRun(ctx, github, run)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("apply guarded rerun: revalidate workflow run: %w", err)
	}

	if current.HeadSHA != action.Effect.HeadSHA {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live rerun attempt or head guard failed", false), nil
	}

	if current.Attempt > run.Attempt {
		return withReceipt(request, operation.OutcomeAlreadyApplied, "rerun was already requested; GitHub exposes a later attempt",
			runReceipt(operation.EffectRerun, run)), nil
	}

	if current.Attempt != run.Attempt || current.Status != "completed" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live rerun attempt or head guard failed", false), nil
	}

	expected := action.Effect.TimeoutConclusion
	if expected == "" {
		expected = "failure"
	}

	if current.Conclusion != expected {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live run is not eligible for rerun", false), nil
	}

	if err := github.Do(ctx, "POST", targetRunPath(run)+"/rerun-failed-jobs", nil); err != nil {
		return operation.Envelope{}, fmt.Errorf("apply guarded rerun: request failed-job rerun: %w", err)
	}

	return withReceipt(request, operation.OutcomeCompleted, fmt.Sprintf("rerun requested for failed attempt %d", run.Attempt),
		runReceipt(operation.EffectRerun, run)), nil
}

func cancel(ctx context.Context, github GitHub, request Request, action databranch.PendingAction) (operation.Envelope, error) {
	if action.Effect == nil || action.Effect.Run == nil || action.Effect.HeadSHA == "" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: cancellation requires a bound run and head", false), nil
	}

	run := *action.Effect.Run

	current, err := readTargetRun(ctx, github, run)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("revalidate cancellation target: %w", err)
	}

	if current.Attempt != run.Attempt || current.HeadSHA != action.Effect.HeadSHA {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live cancellation attempt or head changed", false), nil
	}

	if current.Status == "completed" {
		if current.Conclusion == "cancelled" {
			return withReceipt(request, operation.OutcomeAlreadyApplied, "the bound workflow attempt is cancelled",
				runReceipt(operation.EffectCancel, run)), nil
		}

		return result(request, operation.OutcomePolicyRefused, "policy refused: the workflow attempt already finished without cancellation", false), nil
	}

	if current.Status != "queued" && current.Status != "in_progress" {
		return result(request, operation.OutcomePolicyRefused, "policy refused: live run is not cancellable", false), nil
	}

	if err := github.Do(ctx, "POST", targetRunPath(run)+"/cancel", nil); err != nil {
		return operation.Envelope{}, fmt.Errorf("cancel bound workflow run: %w", err)
	}

	return withReceipt(request, operation.OutcomeCompleted, "cancellation requested for the bound workflow run",
		runReceipt(operation.EffectCancel, run)), nil
}

func runReceipt(effect string, run operation.EffectTargetRun) operation.EffectReceipt {
	return operation.EffectReceipt{
		Effect: effect, Repository: run.Repository,
		URL:       observation.FormatAttemptURL(run.Repository, run.ID, run.Attempt),
		TargetRun: &run,
	}
}

type targetRunState struct {
	Attempt    int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

func targetRunPath(run operation.EffectTargetRun) string {
	return fmt.Sprintf("repos/%s/actions/runs/%d", run.Repository, run.ID)
}

func readTargetRun(ctx context.Context, github GitHub, run operation.EffectTargetRun) (targetRunState, error) {
	var current targetRunState

	err := github.Get(ctx, targetRunPath(run), &current)

	return current, err
}
