package action

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func enableWorkflow(ctx context.Context, github GitHub, request Request, action databranch.PendingAction) (operation.Envelope, error) {
	current, err := readBoundWorkflow(ctx, github, action)
	if err != nil {
		return operation.Envelope{}, err
	}

	switch current.State {
	case "active":
		return withReceipt(request, operation.OutcomeAlreadyApplied, "workflow is already active", *enabledReceipt(action)), nil
	case "disabled_inactivity":
		endpoint := fmt.Sprintf("repos/%s/actions/workflows/%d/enable", action.Repository, current.ID)
		if err := github.Do(ctx, "PUT", endpoint, nil); err != nil {
			return operation.Envelope{}, fmt.Errorf("enable inactive workflow: %w", err)
		}
	default:
		return result(request, operation.OutcomePolicyRefused, "GitHub did not disable this workflow for inactivity", false), nil
	}

	current, err = readBoundWorkflow(ctx, github, action)
	if err != nil {
		return operation.Envelope{}, err
	}

	if current.State != "active" {
		return operation.Envelope{}, errUnobservedEffect
	}

	return withReceipt(request, operation.OutcomeCompleted, "GitHub confirms the workflow is active", *enabledReceipt(action)), nil
}

func readBoundWorkflow(ctx context.Context, github GitHub, action databranch.PendingAction) (observation.Workflow, error) {
	var workflow observation.Workflow
	if action.Effect == nil || action.Effect.WorkflowID <= 0 || action.Effect.WorkflowURL == "" || !operation.ValidRepository(action.Repository) {
		return workflow, errInvalidRequest
	}

	endpoint := fmt.Sprintf("repos/%s/actions/workflows/%d", action.Repository, action.Effect.WorkflowID)
	if err := github.Get(ctx, endpoint, &workflow); err != nil {
		return workflow, fmt.Errorf("read workflow before confirming enable: %w", err)
	}

	if workflow.ID != action.Effect.WorkflowID || workflow.URL != action.Effect.WorkflowURL {
		return workflow, errInvalidRequest
	}

	return workflow, nil
}

func enabledReceipt(action databranch.PendingAction) *operation.EffectReceipt {
	return &operation.EffectReceipt{Effect: operation.EffectEnable, Repository: action.Repository, WorkflowID: action.Effect.WorkflowID, URL: action.Effect.WorkflowURL}
}
