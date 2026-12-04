package action

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestExecuteClaimChecksOwnerAndReconcilesLaterAttempts(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	request.Run.Workflow = OperatorWorkflow
	now := func() time.Time { return request.OccurredAt }
	item := &dashboard.Operations[1]
	item.Owner = &operation.ClaimOwner{Run: request.Run, Ref: "refs/heads/gha"}
	refresh := func(context.Context) (databranch.Dashboard, error) { return dashboard, nil }
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	if _, err := ExecuteClaim(t.Context(), dashboard, item.ID, request.Run, ClaimTarget{GitHub: target}, refresh, now); err == nil || len(target.calls) != 0 {
		t.Fatalf("historical claim execution = %v, calls = %v", err, target.calls)
	}

	item.Owner.Ref = "refs/heads/main"
	unowned := request.Run

	unowned.ID++
	if _, err := ExecuteClaim(t.Context(), dashboard, item.ID, unowned, ClaimTarget{GitHub: target}, refresh, now); err == nil || len(target.calls) != 0 {
		t.Fatalf("unowned execution = %v, calls = %v", err, target.calls)
	}

	stale := func(context.Context) (databranch.Dashboard, error) { return databranch.Dashboard{}, nil }

	event, err := ExecuteClaim(t.Context(), dashboard, item.ID, request.Run, ClaimTarget{GitHub: target}, stale, now)
	if err != nil || event.Outcome != operation.OutcomeStaleBinding || hasWriteCall(target.calls) {
		t.Fatalf("effect whose claim changed: outcome = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}

	event, err = ExecuteClaim(t.Context(), dashboard, item.ID, request.Run, ClaimTarget{GitHub: target}, refresh, now)
	if err != nil || event.Outcome != operation.OutcomeCompleted || !hasWriteCall(target.calls) {
		t.Fatalf("first attempt = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}

	retry := request.Run
	retry.Attempt++
	target.runAttempt, target.calls = 2, nil

	event, err = ExecuteClaim(t.Context(), dashboard, item.ID, retry, ClaimTarget{GitHub: target}, refresh, now)
	if err != nil || event.Outcome != operation.OutcomeAlreadyApplied || hasWriteCall(target.calls) {
		t.Fatalf("reconciliation = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}
}

func TestCredentialScopeRequiresMatchingClaimOwnerAndIntent(t *testing.T) {
	for _, tc := range []struct {
		verb      operation.Action
		want      CredentialScope
		automatic bool
	}{
		{operation.ActionEnable, WorkflowCredential, true},
		{operation.ActionRerun, WorkflowCredential, true},
		{operation.ActionCancel, WorkflowCredential, false},
		{operation.ActionNotify, ContributionCredential, true},
		{operation.ActionApprove, ContributionCredential, false},
		{operation.ActionReject, "", false},
	} {
		t.Run(string(tc.verb), func(t *testing.T) {
			d, request := applyFixture(tc.verb)
			claim := &d.Operations[1]
			run := request.Run
			run.Workflow = OperatorWorkflow
			claim.Owner = &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"}

			got, err := ClaimCredentialScope(d, claim.ID, run, request.OccurredAt)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("operator scope = %q, err=%v", got, err)
			}

			run.Workflow = operation.MonitorWorkflow
			claim.Owner.Run = run
			claim.ID, claim.RequestID = claim.Subject.AutomaticEffectIDs(tc.verb, "")

			got, err = ClaimCredentialScope(d, claim.ID, run, request.OccurredAt)
			if (err == nil) != tc.automatic || tc.automatic && got != tc.want {
				t.Fatalf("monitor scope = %q, err=%v", got, err)
			}

			run.ID++
			if got, err := ClaimCredentialScope(d, claim.ID, run, request.OccurredAt); err == nil || got != "" {
				t.Fatal("scope returned for another monitor's claim")
			}
		})
	}
}
