package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	reruns []string
	err    error
}

func (d *recordingDispatcher) DispatchWorkflow(_ context.Context, repository, workflow, ref string, inputs map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.calls = append(d.calls, dispatchCall{repository: repository, workflow: workflow, ref: ref, inputs: inputs})

	return d.err
}

func (d *recordingDispatcher) Do(_ context.Context, method, path string, _ any) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if method != http.MethodPost {
		return io.ErrUnexpectedEOF
	}

	d.reruns = append(d.reruns, path)

	return d.err
}

type staticDispatchProvider struct{ client *recordingDispatcher }

func (p staticDispatchProvider) DispatchClient(context.Context) (DispatchClient, error) {
	return p.client, nil
}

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
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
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
	if call.workflow != "decision.yml" || call.ref != "gha" || call.inputs["actor"] != operation.OperatorActor ||
		call.inputs["expected_binding"] != request.BindingHash {
		t.Errorf("dispatch = %+v", call)
	}

	wantRunName := "snapforge:decision:op=op-decision-req-duplicate;repo=snapcrafters/example;finding=finding-build;" +
		"proposal=proposal-example;action=action-proposal;request=req-duplicate;parent=op-repair-example;retry=-;actor=jnsgruk;intent=" +
		operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance).Digest()
	if call.inputs["run_name"] != wantRunName {
		t.Errorf("run_name = %q, want %q", call.inputs["run_name"], wantRunName)
	}

	if call.inputs["apply_operation_id"] != "op-apply-req-duplicate" {
		t.Errorf("apply child operation = %q", call.inputs["apply_operation_id"])
	}
}

func TestDispatcherRejectsChangedBindingWithoutDispatch(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})

	_, err := dispatcher.Submit(t.Context(), actionView(), DispatchRequest{
		RequestID: "req-stale", Action: operation.ActionApprove, SubjectID: "action-proposal",
		BindingHash: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	})
	if !errors.Is(err, ErrActionRefused) {
		t.Fatalf("Submit() error = %v, want ErrActionRefused", err)
	}

	if len(client.calls) != 0 {
		t.Fatalf("stale binding caused %d dispatches", len(client.calls))
	}
}

func TestDispatcherScansWithOperatorIdentity(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})

	submission, err := dispatcher.Submit(t.Context(), actionView(), DispatchRequest{RequestID: "req-scan", Action: operation.ActionScan})
	if err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	if submission.State != "submitted" || len(client.calls) != 1 || client.calls[0].workflow != "monitor.yml" {
		t.Fatalf("submission = %+v, calls = %+v", submission, client.calls)
	}

	inputs := client.calls[0].inputs
	if inputs["request_id"] != "req-scan" || inputs["actor"] != operation.OperatorActor || len(inputs) != 2 {
		t.Errorf("scan inputs = %+v", inputs)
	}
}

func TestDispatcherReplaysDurableRequestAfterRestart(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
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
	if err != nil || submission.RequestID != request.RequestID || len(client.calls) != 0 {
		t.Fatalf("durable request replay = %+v, dispatched %d, err = %v", submission, len(client.calls), err)
	}

	request.Action = operation.ActionReject

	if _, err := dispatcher.Submit(t.Context(), view, request); !errors.Is(err, ErrRequestConflict) || len(client.calls) != 0 {
		t.Fatalf("conflicting durable replay = %v, dispatched %d", err, len(client.calls))
	}
}

func TestDispatcherResumesOnlyThePublishedEffectIntent(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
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
	if err != nil || len(client.calls) != 1 || client.calls[0].inputs["request_id"] != request.RequestID {
		t.Fatalf("resume dispatch: %v, calls = %+v", err, client.calls)
	}

	wrong := request
	wrong.BindingHash = "changed"

	_, err = dispatcher.Submit(t.Context(), view, wrong)
	if !errors.Is(err, ErrRequestConflict) || len(client.calls) != 1 {
		t.Fatalf("changed intent = %v, calls = %+v", err, client.calls)
	}

	view.Configuration = map[string]json.RawMessage{"monitor_workflow": json.RawMessage(`"monitor.yaml"`)}
	view.Operations[1].Owner = &operation.ClaimOwner{
		Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 18, Attempt: 1},
		Ref: "refs/heads/gha",
	}

	_, err = dispatcher.Submit(t.Context(), view, request)
	if err != nil || len(client.calls) != 1 || len(client.reruns) != 1 || client.reruns[0] != "repos/clwsgruk/snapforge/actions/runs/18/rerun-failed-jobs" {
		t.Fatalf("decision replay = %v, dispatches = %v, reruns = %v", err, client.calls, client.reruns)
	}

	view.Operations[1].Status, view.Operations[1].Outcome = operation.StatusSucceeded, operation.OutcomeCompleted

	_, err = dispatcher.Submit(t.Context(), view, request)
	if !errors.Is(err, ErrActionRefused) || len(client.calls) != 1 {
		t.Fatalf("completed effect = %v, calls = %+v", err, client.calls)
	}
}

func TestDispatcherUsesCompactInputsAfterVerifiedCutover(t *testing.T) {
	client := &recordingDispatcher{}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})
	view := actionView()
	view.Configuration = map[string]json.RawMessage{"monitor_workflow": json.RawMessage(`"monitor.yaml"`)}

	request := DispatchRequest{
		RequestID: "req-direct", Action: operation.ActionApprove, SubjectID: "action-proposal",
		BindingHash: view.PendingActions[0].BindingHash,
	}
	if _, err := dispatcher.Submit(t.Context(), view, request); err != nil {
		t.Fatal(err)
	}

	if call := client.calls[0]; call.workflow != "decision.yml" || len(call.inputs) != 6 ||
		call.inputs["request_id"] != request.RequestID || call.inputs["subject_id"] != request.SubjectID ||
		call.inputs["actor"] != operation.OperatorActor || call.inputs["expected_binding"] != request.BindingHash {
		t.Fatalf("compact decision dispatch = %+v", call)
	}

	if _, err := dispatcher.Submit(t.Context(), view, DispatchRequest{RequestID: "req-monitor", Action: operation.ActionScan}); err != nil {
		t.Fatal(err)
	}

	if call := client.calls[1]; call.workflow != operation.MonitorWorkflow {
		t.Fatalf("monitor dispatch = %+v", call)
	}
}

func TestDispatcherKeepsAmbiguousScanOnOriginalWorkflow(t *testing.T) {
	client := &recordingDispatcher{err: io.ErrUnexpectedEOF}
	dispatcher := NewDispatcher(staticDispatchProvider{client: client}, DispatcherOptions{
		Repository: "clwsgruk/snapforge", Ref: "gha", Actor: operation.OperatorActor,
	})
	view := actionView()

	request := DispatchRequest{RequestID: "req-ambiguous", Action: operation.ActionScan}
	if _, err := dispatcher.Submit(t.Context(), view, request); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("first dispatch = %v", err)
	}

	client.err = nil

	view.Configuration = map[string]json.RawMessage{"monitor_workflow": json.RawMessage(`"monitor.yaml"`)}
	if _, err := dispatcher.Submit(t.Context(), view, request); !errors.Is(err, ErrActionRefused) || len(client.calls) != 1 {
		t.Fatalf("second dispatch = %v, calls = %+v", err, client.calls)
	}
}
