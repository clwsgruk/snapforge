package dashboard

import (
	"context"
	"errors"
	"io"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type dispatchCall struct {
	repository, workflow, ref string
	inputs                    map[string]string
}

type recordingDispatcher struct {
	mu     sync.Mutex
	calls  []dispatchCall
	reruns []int64
	err    error
}

func (d *recordingDispatcher) DispatchWorkflow(_ context.Context, repository, workflow, ref string, inputs map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.calls = append(d.calls, dispatchCall{repository: repository, workflow: workflow, ref: ref, inputs: inputs})

	return d.err
}

func (d *recordingDispatcher) RerunFailedJobs(_ context.Context, _ string, runID int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.reruns = append(d.reruns, runID)

	return d.err
}

func (d *recordingDispatcher) client(context.Context) (DispatchClient, error) { return d, nil }

func actionView() View {
	return View{
		Trusted: true, MutationsEnabled: true, DataSHA: "0123456789012345678901234567890123456789",
		AllowedControls: []databranch.Control{
			{Action: "scan-now", Enabled: true},
			{Action: "approve", SubjectID: "action-proposal", BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Enabled: true},
		},
		PendingActions: []databranch.PendingAction{{
			ID: "action-proposal", Kind: "proposal-approval", Repository: "snapcrafters/example", FindingID: "finding-build",
			OperationID: "op-repair-example", ProposalID: "proposal-example", Title: "Approve fix", Summary: "Validated proposal",
			State: databranch.ActionPending, BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			CreatedAt: time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC),
		}},
	}
}

func TestDispatcherDeduplicatesDuplicateApproval(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
		Now: func() time.Time { return time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC) },
	})
	request := DispatchRequest{
		RequestID: "req-duplicate", Action: operation.ActionApprove, SubjectID: "action-proposal",
		BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	first, err := dispatcher.Submit(t.Context(), actionView(), request)
	if err != nil {
		t.Fatalf("first Submit(): %v", err)
	}

	refreshed := actionView()
	refreshed.DataSHA = "fedcba9876543210fedcba9876543210fedcba98"

	second, err := dispatcher.Submit(t.Context(), refreshed, request)
	if err != nil {
		t.Fatalf("duplicate Submit(): %v", err)
	}

	if first != second || len(client.calls) != 1 {
		t.Fatalf("submissions = %+v and %+v; dispatch calls = %d", first, second, len(client.calls))
	}

	call := client.calls[0]
	if call.workflow != "decision.yml" || call.ref != "main" || call.repository != "clwsgruk/snapforge" || !maps.Equal(call.inputs, map[string]string{
		"request_id": request.RequestID, "action": "approve", "subject_id": request.SubjectID, "actor": operation.OperatorActor, "expected_binding": request.BindingHash, "guidance": "",
	}) {
		t.Errorf("dispatch = %+v", call)
	}
}

func TestDispatcherRejectsChangedBindingWithoutDispatch(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})

	_, err := dispatcher.Submit(t.Context(), actionView(), DispatchRequest{
		RequestID: "req-stale", Action: operation.ActionApprove, SubjectID: "action-proposal",
		BindingHash: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	})
	if !errors.Is(err, ErrActionRefused) {
		t.Fatalf("Submit() error = %v, want ErrActionRefused", err)
	}

	if len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("stale binding caused %d dispatches", len(client.calls))
	}
}

func TestDispatcherScansWithOperatorIdentity(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})

	submission, err := dispatcher.Submit(t.Context(), actionView(), DispatchRequest{RequestID: "req-scan", Action: operation.ActionScan})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	if submission.State != "submitted" || len(client.calls) != 1 || client.calls[0].workflow != operation.MonitorWorkflow {
		t.Fatalf("submission = %+v, calls = %+v", submission, client.calls)
	}

	inputs := client.calls[0].inputs
	if !maps.Equal(inputs, map[string]string{"actor": operation.OperatorActor, "request_id": "req-scan"}) {
		t.Errorf("scan inputs = %+v", inputs)
	}
}

func TestDispatcherReplaysDurableRequestAfterRestart(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})
	request := DispatchRequest{
		RequestID: "req-durable", Action: operation.ActionApprove, SubjectID: "action-proposal",
		BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance)
	view := actionView()
	view.AllowedControls = nil
	view.PendingActions = nil
	view.Operations = []Operation{{
		Operation: databranch.Operation{
			ID: "op-decision-req-durable", RequestID: request.RequestID, Intent: &intent,
			Kind: operation.KindDecision, Status: operation.StatusSucceeded, Outcome: operation.OutcomeApproved,
		},
	}}

	submission, err := dispatcher.Submit(t.Context(), view, request)
	if err != nil || submission.RequestID != request.RequestID || len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("durable request replay = %+v, dispatched %d, err = %v", submission, len(client.calls), err)
	}

	request.Action = operation.ActionReject

	if _, err := dispatcher.Submit(t.Context(), view, request); !errors.Is(err, ErrRequestConflict) || len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("conflicting durable replay = %v, dispatched %d", err, len(client.calls))
	}
}

func TestDispatcherResumesOnlyThePublishedEffectIntent(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})
	view := actionView()
	item := &view.PendingActions[0]
	request := DispatchRequest{
		Action: operation.ActionApprove, RequestID: "req-durable", SubjectID: item.ID,
		BindingHash: item.BindingHash, Reconcile: true,
	}
	item.State, item.RequestID = databranch.ActionApproved, request.RequestID
	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, "")
	view.AllowedControls = nil
	view.Operations = []Operation{
		{Operation: databranch.Operation{
			ID: "op-decision-req-durable", Kind: operation.KindDecision, RequestID: request.RequestID, Intent: &intent,
			Status: operation.StatusSucceeded, Outcome: operation.OutcomeApproved,
			Subject: operation.Subject{Repository: item.Repository, FindingID: item.FindingID, ProposalID: item.ProposalID, ActionID: item.ID},
			Lineage: operation.Lineage{ParentOperationID: item.OperationID},
		}},
		{Operation: databranch.Operation{
			ID: "op-apply-req-durable", Kind: operation.KindApply, RequestID: request.RequestID, Intent: &intent,
			Status: operation.StatusUnknown, Outcome: operation.OutcomeUnknown,
			Subject: operation.Subject{Repository: item.Repository, FindingID: item.FindingID, ProposalID: item.ProposalID, ActionID: item.ID},
			Lineage: operation.Lineage{ParentOperationID: item.OperationID},
		}},
	}

	_, err := dispatcher.Submit(t.Context(), view, request)
	if !errors.Is(err, ErrActionRefused) || len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("resume dispatch: %v, calls = %+v", err, client.calls)
	}

	wrong := request
	wrong.BindingHash = "changed"

	_, err = dispatcher.Submit(t.Context(), view, wrong)
	if !errors.Is(err, ErrRequestConflict) || len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("changed intent = %v, calls = %+v", err, client.calls)
	}

	view.Operations[1].Owner = &operation.ClaimOwner{
		Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 18, Attempt: 1},
		Ref: "refs/heads/main",
	}

	_, err = dispatcher.Submit(t.Context(), view, request)
	if err != nil || len(client.calls) != 0 || len(client.reruns) != 1 || client.reruns[0] != 18 {
		t.Fatalf("decision replay = %v, dispatches = %v, reruns = %v", err, client.calls, client.reruns)
	}

	view.Operations[1].Status, view.Operations[1].Outcome = operation.StatusSucceeded, operation.OutcomeCompleted

	_, err = dispatcher.Submit(t.Context(), view, request)
	if !errors.Is(err, ErrActionRefused) || len(client.calls) != 0 || len(client.reruns) != 1 {
		t.Fatalf("completed effect = %v, calls = %+v", err, client.calls)
	}
}

func TestDispatcherRetriesAmbiguousScanWithTheSameRequest(t *testing.T) {
	client := &recordingDispatcher{err: io.ErrUnexpectedEOF}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})
	view := actionView()

	request := DispatchRequest{RequestID: "req-ambiguous", Action: operation.ActionScan}
	if _, err := dispatcher.Submit(t.Context(), view, request); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("first dispatch = %v", err)
	}

	client.err = nil

	if _, err := dispatcher.Submit(t.Context(), view, request); err != nil || len(client.calls) != 2 || client.calls[0].inputs["request_id"] != client.calls[1].inputs["request_id"] {
		t.Fatalf("second dispatch = %v, calls = %+v", err, client.calls)
	}
}

func TestDispatcherRefusesDeferredMonitorAction(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(client.client, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "main", Actor: operation.OperatorActor,
	})
	view := actionView()
	view.AllowedControls = nil
	action := view.PendingActions[0]

	_, err := dispatcher.Submit(t.Context(), view, DispatchRequest{RequestID: "req-early", Action: operation.ActionApprove, SubjectID: action.ID, BindingHash: action.BindingHash})
	if !errors.Is(err, ErrActionRefused) || len(client.calls)+len(client.reruns) != 0 {
		t.Fatalf("deferred action dispatched: %v, calls %v", err, client.calls)
	}
}

func TestDispatcherRejectsUnavailableScans(t *testing.T) {
	for name, disable := range map[string]func(*View){
		"disabled":   func(v *View) { v.AllowedControls[0].Enabled = false },
		"absent":     func(v *View) { v.AllowedControls = nil },
		"stale":      func(v *View) { v.Stale = true },
		"historical": func(v *View) { v.MutationsEnabled = false },
		"untrusted":  func(v *View) { v.Trusted = false },
	} {
		t.Run(name, func(t *testing.T) {
			client := &recordingDispatcher{}
			d := NewDispatcher(client.client, DispatcherOptions{Actor: operation.OperatorActor})
			view := actionView()
			disable(&view)

			_, err := d.Submit(t.Context(), view, DispatchRequest{RequestID: "req-disabled", Action: operation.ActionScan})
			if !errors.Is(err, ErrActionRefused) || len(client.calls)+len(client.reruns) != 0 {
				t.Fatalf("scan refusal = %v, dispatches %v, reruns %v", err, client.calls, client.reruns)
			}
		})
	}
}
