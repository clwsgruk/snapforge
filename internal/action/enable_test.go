package action

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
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

func enableFixture() (databranch.Dashboard, Request, observation.Workflow) {
	url := "https://github.com/snapcrafters/example/blob/main/.github/workflows/check.yml"
	d, request := applyFixture(operation.ActionEnable)
	repo := request.Subject.Repository
	workflow := observation.Workflow{Repository: repo, ID: 123, State: "disabled_inactivity", URL: url}
	d.PendingActions[0].Kind = string(operation.ActionEnable)
	d.PendingActions[0].Effect = &databranch.EffectBinding{WorkflowID: workflow.ID, WorkflowURL: url}
	d.Observations.DisabledWorkflows = []observation.Workflow{workflow}
	d.LastScan = &databranch.Scan{ID: "scan-one", Status: databranch.ScanComplete}
	d.Coverage = []databranch.RepositoryCoverage{{Repository: repo, ScanID: d.LastScan.ID, CollectedAt: request.OccurredAt}}
	d.Findings = []observation.Finding{{
		ID: request.Subject.FindingID, Kind: observation.WorkflowInactivity, Status: observation.FindingOpen, Repository: repo,
		SourceURL: url, Fingerprint: workflow.InactivityFingerprint(), LastSeenAt: request.OccurredAt,
	}}

	return d, request, workflow
}

func TestEnableOnlyForCurrentInactivity(t *testing.T) {
	d, request, workflow := enableFixture()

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
			target := &workflowTarget{current: workflow}
			target.current.State = test.state

			event, err := Execute(t.Context(), d, request, Dependencies{GitHub: target})
			if err != nil || event.Outcome != test.outcome || !slices.Equal(target.methods, test.methods) {
				t.Fatalf("outcome %s, calls %v, err %v", event.Outcome, target.methods, err)
			}

			if event.Outcome == operation.OutcomePolicyRefused {
				return
			}

			if event.Receipt == nil || event.Receipt.WorkflowID != 123 || event.Receipt.URL != workflow.URL || event.Receipt.Validate() != nil {
				t.Fatalf("receipt = %+v", event.Receipt)
			}

			target.methods = nil

			confirmed, err := reconcileEffect(t.Context(), Dependencies{GitHub: target}, request, d.PendingActions[0], request.OccurredAt)
			if err != nil || confirmed.Outcome != operation.OutcomeAlreadyApplied || !slices.Equal(target.methods, []string{"GET"}) {
				t.Fatalf("recovery outcome %s, calls %v, err %v", confirmed.Outcome, target.methods, err)
			}
		})
	}
}

func TestEnableRejectsStaleObservationBeforeTargetRead(t *testing.T) {
	d, request, workflow := enableFixture()
	d.Coverage[0].Stale = true
	target := &workflowTarget{current: workflow}

	event, err := Execute(t.Context(), d, request, Dependencies{GitHub: target})
	if err != nil || event.Outcome != operation.OutcomeStaleBinding || len(target.methods) != 0 {
		t.Fatalf("stale approval outcome %s, calls %v, err %v", event.Outcome, target.methods, err)
	}
}

func TestOperatorCanRequestEnableAfterAutomaticSkip(t *testing.T) {
	d, request, _ := enableFixture()
	d.PendingActions[0].State = databranch.ActionPending
	d.PendingActions[0].RequestID = "req-auto-skipped"
	d.Operations = nil
	run := request.Run
	run.Workflow = OperatorWorkflow
	input := DecisionInput{
		RequestID: request.RequestID, Action: operation.ActionEnable, SubjectID: request.SubjectID,
		ExpectedBinding: request.ExpectedBinding, Actor: request.Actor,
	}

	decision, err := EvaluateDispatch(d, input, run, request.OccurredAt)
	if err != nil || decision.Outcome != operation.OutcomeApproved || !decision.Intent.Authorizes(decision.Outcome) {
		t.Fatalf("manual re-enable decision outcome %s, err %v", decision.Outcome, err)
	}

	d.AllowedControls = nil

	decision, err = EvaluateDispatch(d, input, run, request.OccurredAt)
	if err != nil || decision.Outcome != operation.OutcomeStaleBinding {
		t.Fatalf("decision without control outcome %s, err %v", decision.Outcome, err)
	}
}
