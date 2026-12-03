package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const applyBinding = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type targetCall struct {
	method, path string
}

type fakeTarget struct {
	calls      []targetCall
	runAttempt int
	headSHA    string
	status     string
	conclusion string
}

func (f *fakeTarget) Get(_ context.Context, _ string, target any) error {
	f.calls = append(f.calls, targetCall{method: "GET"})

	attempt := f.runAttempt
	if attempt == 0 {
		attempt = 1
	}

	encoded := []byte(fmt.Sprintf(`{"run_attempt":%d,"head_sha":%q,"status":%q,"conclusion":%q}`, attempt, f.headSHA, f.status, f.conclusion))

	return json.Unmarshal(encoded, target)
}

func (f *fakeTarget) Do(_ context.Context, method, path string, _ any) error {
	f.calls = append(f.calls, targetCall{method: method, path: path})

	return nil
}

func applyFixture(action operation.Action) (databranch.Dashboard, Request) {
	now := time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC)
	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"}
	lineage := operation.Lineage{ParentOperationID: "op-repair-one"}
	pending := databranch.PendingAction{
		ID: "action-one", Repository: subject.Repository, FindingID: subject.FindingID, OperationID: lineage.ParentOperationID,
		State: databranch.ActionApproved, RequestID: "req-one", BindingHash: applyBinding, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		Effect: &databranch.EffectBinding{
			Run: &operation.EffectTargetRun{Repository: subject.Repository, ID: 99, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
		},
	}
	intent := operation.NewIntent(action, pending.ID, applyBinding, "")
	decision := databranch.Operation{
		ID: "op-decision-req-one", Kind: operation.KindDecision, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeApproved, Subject: subject, Lineage: lineage, RequestID: "req-one", Intent: &intent,
	}
	request := Request{
		OperationID: "op-apply-req-one", RequestID: "req-one", Action: action, SubjectID: pending.ID,
		ExpectedBinding: applyBinding, Actor: operation.OperatorActor, Subject: subject, Lineage: lineage,
		Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: "apply.yml", ID: 43, Attempt: 1}, OccurredAt: now,
	}

	reservation := databranch.Operation{
		ID: request.OperationID, Kind: operation.KindApply, Status: operation.StatusPending, Intent: &intent,
		RequestID: request.RequestID, Subject: request.Subject, Lineage: request.Lineage, CreatedAt: now,
		Phases: []databranch.Phase{{Status: databranch.PhaseQueued, Run: request.Run}},
	}

	return databranch.Dashboard{
		PendingActions: []databranch.PendingAction{pending}, Operations: []databranch.Operation{decision, reservation},
		AllowedControls: []databranch.Control{{Action: string(action), SubjectID: pending.ID, BindingHash: applyBinding, Enabled: true}},
	}, request
}

func TestExecuteWithoutCredentialRecordsSkipAfterBindingChecks(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeSkippedNoWriteCredential || envelope.Reason != "skipped: no write credential" || !envelope.OperatorRetryAllowed {
		t.Fatalf("skip envelope = %+v", envelope)
	}
}

func TestExecuteRejectsStaleApprovalWithZeroTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.PendingActions[0].BindingHash = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
		t.Fatalf("stale outcome = %s, target calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteRerunsOnlyTheBoundFailedAttempt(t *testing.T) {
	for _, attempt := range []int{1, 2, 37} {
		dashboard, request := applyFixture(operation.ActionRerun)
		dashboard.PendingActions[0].Effect.Run.Attempt = attempt
		target := &fakeTarget{runAttempt: attempt, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

		envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
		if err != nil || envelope.Outcome != operation.OutcomeCompleted || envelope.Receipt == nil || envelope.Receipt.Validate() != nil ||
			envelope.Receipt.TargetRun.Attempt != attempt || len(target.calls) != 2 || target.calls[1] != (targetCall{"POST", "repos/snapcrafters/example/actions/runs/99/rerun-failed-jobs"}) {
			t.Fatalf("bound attempt %d: outcome %s, calls %+v, err %v", attempt, envelope.Outcome, target.calls, err)
		}
	}

	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.PendingActions[0].Effect.Run.Attempt = 2
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil || envelope.Outcome != operation.OutcomePolicyRefused || hasWriteCall(target.calls) {
		t.Fatalf("earlier live attempt: outcome %s, calls %+v, err %v", envelope.Outcome, target.calls, err)
	}
}

func TestRerunRecognizesLaterAttemptOnlyAtBoundHead(t *testing.T) {
	for _, tc := range []struct {
		name string
		head string
		want operation.Outcome
	}{
		{name: "same head", head: strings.Repeat("a", 40), want: operation.OutcomeAlreadyApplied},
		{name: "changed head", head: strings.Repeat("b", 40), want: operation.OutcomePolicyRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := applyFixture(operation.ActionRerun)
			target := &fakeTarget{runAttempt: 2, headSHA: tc.head, status: "in_progress"}

			envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
			if err != nil || envelope.Outcome != tc.want || len(target.calls) != 1 || target.calls[0].method != "GET" {
				t.Fatalf("rerun outcome = %s, want %s, calls = %+v, error = %v", envelope.Outcome, tc.want, target.calls, err)
			}
		})
	}
}

func TestExecuteCancelRechecksHeadBeforeWriting(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionCancel)
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("b", 40), status: "in_progress"}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomePolicyRefused || len(target.calls) != 1 || target.calls[0].method != "GET" {
		t.Fatalf("changed-head outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteInvalidatedReservationHasZeroTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.PendingActions[0].State = databranch.ActionInvalidated
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
		t.Fatalf("invalidated-reservation outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteReplayReturnsOriginalOutcomeWithoutTargetCalls(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	intent := request.intent()
	dashboard.Operations[1] = databranch.Operation{
		ID: request.OperationID, Kind: operation.KindApply, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeCompleted, Reason: "original rerun receipt", Subject: request.Subject,
		Lineage: request.Lineage, RequestID: request.RequestID, Intent: &intent,
	}
	target := &fakeTarget{}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Reason != "original rerun receipt" || len(target.calls) != 0 {
		t.Fatalf("replay envelope = %+v, target calls = %+v", envelope, target.calls)
	}
}

func TestReenteringApplyOnlyConfirmsObservedRunEffects(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	dashboard.Operations[1].Status, dashboard.Operations[1].Outcome = operation.StatusUnknown, operation.OutcomeUnknown
	request.Run.ID++
	dashboard.PendingActions[0].Effect.Run.Attempt = 2
	target := &fakeTarget{runAttempt: 2, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	_, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("uncertain effect response = %v, calls = %+v", err, target.calls)
	}

	target.runAttempt = 3

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil ||
		envelope.Receipt.TargetRun.Attempt != 2 || hasWriteCall(target.calls) {
		t.Fatalf("confirmed effect = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}

	request.ExpectedBinding = "changed"
	target.calls = nil

	_, err = Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if !errors.Is(err, errInvalidRequest) || len(target.calls) != 0 {
		t.Fatalf("changed intent = %v, calls = %+v", err, target.calls)
	}
}

func TestCancellationRefusesNaturallyCompletedRun(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionCancel)
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "success"}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil || envelope.Outcome != operation.OutcomePolicyRefused || envelope.Receipt != nil || hasWriteCall(target.calls) {
		t.Fatalf("completed-run cancellation = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}
}
