package action

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type workflowTarget struct {
	current observation.Workflow
	methods []string
}

func (f *workflowTarget) Get(_ context.Context, path string, target any) error {
	if path != "repos/snapcrafters/example/actions/workflows/123" {
		return fmt.Errorf("%w: unexpected GET %s", errInvalidRequest, path)
	}

	f.methods = append(f.methods, "GET")
	*target.(*observation.Workflow) = f.current

	return nil
}

func (f *workflowTarget) Do(_ context.Context, method, path string, _ any) error {
	if method != "PUT" || path != "repos/snapcrafters/example/actions/workflows/123/enable" {
		return fmt.Errorf("%w: unexpected %s %s", errInvalidRequest, method, path)
	}

	f.methods = append(f.methods, method)
	f.current.State = "active"

	return nil
}

func TestEnableOnlyForCurrentInactivity(t *testing.T) {
	url := "https://github.com/snapcrafters/example/blob/main/.github/workflows/check.yml"
	action := snapshot.PendingAction{Repository: "snapcrafters/example", Effect: &snapshot.EffectBinding{WorkflowID: 123, WorkflowURL: url}}
	_, request := applyFixture(operation.ActionEnable)

	for _, test := range []struct {
		state   string
		methods []string
		outcome operation.Outcome
	}{
		{"disabled_inactivity", []string{"GET", "PUT", "GET"}, operation.OutcomeCompleted},
		{"disabled_manually", []string{"GET"}, operation.OutcomePolicyRefused},
		{"disabled_fork", []string{"GET"}, operation.OutcomePolicyRefused},
		{"unknown", []string{"GET"}, operation.OutcomePolicyRefused},
		{"active", []string{"GET"}, operation.OutcomeAlreadyApplied},
	} {
		t.Run(test.state, func(t *testing.T) {
			target := &workflowTarget{current: observation.Workflow{ID: 123, State: test.state, URL: url}}

			event, err := enableWorkflow(t.Context(), target, request, action)
			if err != nil || event.Outcome != test.outcome || !slices.Equal(target.methods, test.methods) {
				t.Fatalf("outcome %s, calls %v, err %v", event.Outcome, target.methods, err)
			}

			if event.Outcome == operation.OutcomePolicyRefused {
				return
			}

			if event.Receipt == nil || event.Receipt.WorkflowID != 123 || event.Receipt.URL != url || event.Receipt.Validate() != nil {
				t.Fatalf("receipt = %+v", event.Receipt)
			}

			target.methods = nil

			confirmed, err := reconcileEffect(t.Context(), Dependencies{GitHub: target}, request, action, request.OccurredAt)
			if err != nil || confirmed.Outcome != operation.OutcomeAlreadyApplied || !slices.Equal(target.methods, []string{"GET"}) {
				t.Fatalf("recovery outcome %s, calls %v, err %v", confirmed.Outcome, target.methods, err)
			}
		})
	}
}
