package action

import (
	"context"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// PlanAutomatic reports whether a protected workflow may admit or reconcile
// an exact automatic reservation. An admission must be confirmed by the
// publisher before the caller enters the target-writes environment.
func PlanAutomatic(d snapshot.Dashboard, binding operation.AutomaticEffectBinding, run operation.Run, now time.Time) (operation.Envelope, string, error) {
	reservation, request, err := automaticRequest(d, binding, run, now)
	if err != nil {
		return operation.Envelope{}, "", err
	}

	if reservation.Status.Terminal() && !reservation.ApplyNeedsReconciliation() {
		return operation.Envelope{}, "", nil
	}

	if reservation.Status == operation.StatusPending {
		if _, current := snapshot.AutomaticEffectFor(d, reservation, false); !current {
			return operation.Envelope{}, "", nil
		}

		intent := request.intent()
		admission := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: operation.RequestEventID(operation.KindApply, request.OperationID+"-admit", run),
			OperationID: request.OperationID, Kind: operation.KindApply, Status: operation.StatusRunning,
			Run: &run, OccurredAt: request.OccurredAt, Subject: request.Subject, Lineage: request.Lineage,
			Actor: request.Actor, RequestID: request.RequestID, Intent: &intent,
		}

		return admission, "admit", nil
	}

	if _, eligible := snapshot.AutomaticEffectFor(d, reservation, true); eligible && len(reservation.Phases) > 0 {
		return operation.Envelope{}, "reconcile", nil
	}

	return operation.Envelope{}, "", nil
}

// ExecuteAutomatic performs only an admitted rerun or FYI. Re-entries can
// establish an existing remote receipt through reads.
func ExecuteAutomatic(ctx context.Context, d snapshot.Dashboard, binding operation.AutomaticEffectBinding, run operation.Run, now time.Time, github GitHub, reconcileOnly bool) (operation.Envelope, error) {
	reservation, request, err := automaticRequest(d, binding, run, now)
	if err != nil {
		return operation.Envelope{}, err
	}

	if reservation.Status == operation.StatusPending || len(reservation.Phases) == 0 ||
		(reservation.Status.Terminal() && !reservation.ApplyNeedsReconciliation()) {
		return operation.Envelope{}, fmt.Errorf("%w: automatic effect has no open admission", errInvalidRequest)
	}

	reconcile := reconcileOnly || !admittedAutomaticRun(reservation, run)

	action, available := snapshot.AutomaticEffectFor(d, reservation, reconcile)
	if !available {
		if reconcile {
			return operation.Envelope{}, errUnobservedEffect
		}

		return result(request, operation.OutcomeStaleBinding, "stale binding: the latest scan no longer authorizes the effect", false), nil
	}

	if reconcile {
		return reconcileEffect(ctx, Dependencies{GitHub: github}, request, action, reservation.CreatedAt)
	}

	if github == nil {
		return result(request, operation.OutcomeSkippedNoWriteCredential, "skipped: no write credential", false), nil
	}

	return executeAutomaticEffect(ctx, github, request, action)
}

func executeAutomaticEffect(ctx context.Context, github GitHub, request Request, action snapshot.PendingAction) (operation.Envelope, error) {
	switch request.Action {
	case operation.ActionEnable:
		return enableWorkflow(ctx, github, request, action)
	case operation.ActionRerun:
		return rerun(ctx, github, request, action)
	case operation.ActionNotify:
		return notify(ctx, github, request, action)
	default:
		return operation.Envelope{}, errInvalidRequest
	}
}

func automaticRequest(d snapshot.Dashboard, binding operation.AutomaticEffectBinding, run operation.Run, now time.Time) (snapshot.Operation, Request, error) {
	if err := binding.Validate(); err != nil {
		return snapshot.Operation{}, Request{}, err
	}

	if run.Workflow != operation.AutomaticEffectWorkflow || !operation.ValidRepository(run.Repository) ||
		run.ID <= 0 || run.Attempt <= 0 || now.IsZero() {
		return snapshot.Operation{}, Request{}, errInvalidRequest
	}

	for _, op := range d.Operations {
		if op.ID != binding.OperationID {
			continue
		}

		if op.Kind != operation.KindApply || op.RequestID != binding.RequestID || op.Subject != binding.Subject || op.Lineage != binding.Lineage ||
			op.Intent == nil || !operation.AutomaticEffectAction(op.Intent.Action) || op.Intent.Digest() != binding.IntentDigest ||
			op.Intent.SubjectID != binding.Subject.ActionID || op.Intent.GuidanceDigest != "" {
			break
		}

		request := Request{
			OperationID: op.ID, RequestID: op.RequestID, Action: op.Intent.Action, SubjectID: op.Intent.SubjectID,
			ExpectedBinding: op.Intent.ExpectedBinding, Actor: operation.AutomaticRepairActor, Subject: op.Subject,
			Lineage: op.Lineage, Run: run, OccurredAt: now.UTC(),
		}

		return op, request, nil
	}

	return snapshot.Operation{}, Request{}, fmt.Errorf("%w: automatic effect reservation differs from the dispatch", errInvalidRequest)
}

func admittedAutomaticRun(reservation snapshot.Operation, run operation.Run) bool {
	if reservation.Status != operation.StatusRunning {
		return false
	}

	for _, phase := range reservation.Phases {
		if phase.Status == snapshot.PhaseInProgress && phase.Run == run {
			return true
		}
	}

	return false
}
