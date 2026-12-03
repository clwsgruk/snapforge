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

	unowned := request.Run

	unowned.ID++
	if _, err := ExecuteClaim(t.Context(), dashboard, item.ID, unowned, target, refresh, now); err == nil || len(target.calls) != 0 {
		t.Fatalf("unowned execution = %v, calls = %v", err, target.calls)
	}

	stale := func(context.Context) (databranch.Dashboard, error) { return databranch.Dashboard{}, nil }

	event, err := ExecuteClaim(t.Context(), dashboard, item.ID, request.Run, target, stale, now)
	if err != nil || event.Outcome != operation.OutcomeStaleBinding || hasWriteCall(target.calls) {
		t.Fatalf("effect whose claim changed: outcome = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}

	event, err = ExecuteClaim(t.Context(), dashboard, item.ID, request.Run, target, refresh, now)
	if err != nil || event.Outcome != operation.OutcomeCompleted || !hasWriteCall(target.calls) {
		t.Fatalf("first attempt = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}

	retry := request.Run
	retry.Attempt++
	target.runAttempt, target.calls = 2, nil

	event, err = ExecuteClaim(t.Context(), dashboard, item.ID, retry, target, refresh, now)
	if err != nil || event.Outcome != operation.OutcomeAlreadyApplied || hasWriteCall(target.calls) {
		t.Fatalf("reconciliation = %q, calls = %v, err = %v", event.Outcome, target.calls, err)
	}
}
