package dashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func revisionView() View {
	view := actionView()
	view.AllowedControls = append(view.AllowedControls, databranch.Control{
		Action: "revise", SubjectID: "action-proposal", BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Enabled: true,
	})
	view.PendingActions[0].Review = &databranch.ProposalReview{BaseSHA: strings.Repeat("b", 40)}
	view.Operations = []Operation{{
		Operation: databranch.Operation{
			ID: "op-repair-example", Kind: operation.KindRepair, Status: operation.StatusSucceeded,
			Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-build"},
			Budget:  &databranch.RepairBudget{MaxIterations: 3, UsedIterations: 1},
		},
	}}
	view.Findings = []observation.Finding{{
		ID: "finding-build", Repository: "snapcrafters/example", Status: observation.FindingOpen,
		Summary: "snapcraft pack failed", ObservationRef: "scan-current",
	}}
	view.ClassificationHistory = []observation.Classification{{
		FindingID: "finding-build", Repository: "snapcrafters/example", Revision: 1,
		Disposition: observation.NonTransient, Summary: "Source defect in the snap", Evidence: []string{"compiler exited 1"}, Authoritative: true,
	}}

	return view
}

func TestRepairInputsUsePacketFContractAndRemainingBudget(t *testing.T) {
	dispatcher := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})
	request := DispatchRequest{
		RequestID: "req-revise", Action: operation.ActionRevise, SubjectID: "action-proposal",
		BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Guidance: "Preserve the existing icon path",
	}

	view := revisionView()

	_, inputs, _, err := dispatcher.inputs(view, request)
	if err != nil {
		t.Fatalf("inputs(): %v", err)
	}

	checks := map[string]string{
		"repair_operation_id": "op-repair-revision-req-revise", "repair_iteration": "1",
		"finding_summary": "snapcraft pack failed", "classification_summary": "Source defect in the snap",
		"classification_evidence_json": `["compiler exited 1"]`, "base_sha": strings.Repeat("b", 40),
		"context_ref": "scan-current", "guidance": request.Guidance,
	}
	for key, want := range checks {
		if inputs[key] != want {
			t.Errorf("input %s = %q, want %q", key, inputs[key], want)
		}
	}

	view.ClassificationHistory[0].Evidence = nil

	_, inputs, _, err = dispatcher.inputs(view, request)
	if err != nil || inputs["classification_evidence_json"] != "[]" {
		t.Fatalf("nil evidence inputs = %+v, err = %v", inputs, err)
	}
}

func TestRetryInputsStartFreshLinkedRepair(t *testing.T) {
	view := revisionView()
	view.PendingActions = nil
	view.AllowedControls = []databranch.Control{{Action: "retry", SubjectID: "op-repair-example", Enabled: true}}
	view.Operations[0].Status = operation.StatusFailed
	view.Operations[0].Outcome = operation.OutcomeValidationExhausted
	view.Operations[0].OperatorRetryAllowed = true
	dispatcher := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
		Now: func() time.Time { return time.Unix(0, 0) },
	})

	_, inputs, _, err := dispatcher.inputs(view, DispatchRequest{
		RequestID: "req-retry", Action: operation.ActionRetry, SubjectID: "op-repair-example",
	})
	if err != nil {
		t.Fatalf("inputs(): %v", err)
	}

	if inputs["repair_operation_id"] != "op-repair-retry-req-retry" || inputs["repair_iteration"] != "0" ||
		inputs["base_sha"] != "" || inputs["retry_of"] != "op-repair-example" {
		t.Fatalf("retry inputs = %+v", inputs)
	}
}
