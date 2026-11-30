package branch

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const testAgentImage = "ghcr.io/clwsgruk/snapforge-agent@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func revisionView() View {
	view := actionView()
	view.AllowedControls = append(view.AllowedControls, snapshot.Control{
		Action: "revise", SubjectID: "action-proposal", BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Enabled: true,
	})
	view.PendingActions[0].Review = &snapshot.ProposalReview{BaseSHA: strings.Repeat("b", 40)}
	view.Operations = []Operation{{
		Operation: snapshot.Operation{
			ID: "op-repair-example", Kind: operation.KindRepair, Status: operation.StatusSucceeded,
			Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-build"},
			Budget:  &snapshot.RepairBudget{MaxIterations: 3, UsedIterations: 1},
		},
	}}
	view.Findings = []harness.Finding{{
		ID: "finding-build", Repository: "snapcrafters/example", Status: harness.FindingOpen,
		Summary: "snapcraft pack failed", ObservationRef: "scan-current",
	}}
	view.ClassificationHistory = []harness.Classification{{
		FindingID: "finding-build", Repository: "snapcrafters/example", Revision: 1,
		Disposition: harness.NonTransient, Summary: "Source defect in the snap", Evidence: []string{"compiler exited 1"}, Authoritative: true,
	}}

	return view
}

func TestRepairInputsUsePacketFContractAndRemainingBudget(t *testing.T) {
	dispatcher := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor, AgentImage: testAgentImage,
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
		"context_ref": "scan-current", "agent_image": testAgentImage, "guidance": request.Guidance,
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

func TestRepairInputsRequirePinnedAgentImage(t *testing.T) {
	dispatcher := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})

	_, _, _, err := dispatcher.inputs(revisionView(), DispatchRequest{
		RequestID: "req-revise", Action: operation.ActionRevise, SubjectID: "action-proposal",
		BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Guidance: "Revise",
	})
	if !errors.Is(err, ErrActionRefused) {
		t.Fatalf("inputs() error = %v, want ErrActionRefused", err)
	}
}

func TestRetryInputsStartFreshLinkedRepair(t *testing.T) {
	view := revisionView()
	view.PendingActions = nil
	view.AllowedControls = []snapshot.Control{{Action: "retry", SubjectID: "op-repair-example", Enabled: true}}
	view.Operations[0].Status = operation.StatusFailed
	view.Operations[0].Outcome = operation.OutcomeValidationExhausted
	view.Operations[0].OperatorRetryAllowed = true
	dispatcher := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor, AgentImage: testAgentImage,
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
