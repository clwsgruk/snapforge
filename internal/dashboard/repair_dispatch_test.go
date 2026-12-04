package dashboard

import (
	"errors"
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

func TestRevisionDispatchBindsOnlyThePublishedSubject(t *testing.T) {
	view := revisionView()
	req := DispatchRequest{RequestID: "req-revise", Action: operation.ActionRevise, SubjectID: view.PendingActions[0].ID, BindingHash: view.PendingActions[0].BindingHash}

	d := NewDispatcher(staticDispatchProvider{client: &recordingDispatcher{}}, DispatcherOptions{Actor: operation.OperatorActor})
	if _, _, _, err := d.inputs(view, req); !errors.Is(err, ErrActionRefused) {
		t.Fatalf("empty guidance error = %v", err)
	}

	req.Guidance = "Retain the previous layout"

	_, inputs, _, err := d.inputs(view, req)
	if err != nil || len(inputs) != 6 || inputs["guidance"] != req.Guidance || inputs["expected_binding"] != req.BindingHash {
		t.Fatalf("revision inputs = %+v, %v", inputs, err)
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
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
		Now: func() time.Time { return time.Unix(0, 0) },
	})

	_, inputs, _, err := dispatcher.inputs(view, DispatchRequest{
		RequestID: "req-retry", Action: operation.ActionRetry, SubjectID: "op-repair-example",
	})
	if err != nil {
		t.Fatalf("inputs(): %v", err)
	}

	if len(inputs) != 6 || inputs["action"] != "retry" || inputs["subject_id"] != "op-repair-example" {
		t.Fatalf("retry inputs = %+v", inputs)
	}
}
