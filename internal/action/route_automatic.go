package action

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// AutomaticDispatcher reads public eligibility facts and dispatches only the
// dedicated automatic effect workflow.
type AutomaticDispatcher interface {
	Get(context.Context, string, any) error
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
}

// RouteAutomatic dispatches a bounded batch from a confirmed, current scan.
// The automatic worker publishes admission before its first target write.
func RouteAutomatic(ctx context.Context, client AutomaticDispatcher, d snapshot.Dashboard, scan operation.Run, now time.Time) (int, error) {
	if d.LastScan == nil || d.LastScan.Run != scan {
		return 0, nil
	}

	operations := slices.Clone(d.Operations)
	slices.SortFunc(operations, func(left, right snapshot.Operation) int {
		if left.Status == operation.StatusPending && right.Status != operation.StatusPending {
			return -1
		}

		if left.Status != operation.StatusPending && right.Status == operation.StatusPending {
			return 1
		}

		if order := left.UpdatedAt.Compare(right.UpdatedAt); order != 0 {
			return order
		}

		return strings.Compare(left.ID, right.ID)
	})

	const (
		dispatchLimit      = 10
		cooldownCheckLimit = 30
	)

	var (
		count, dispatchAttempts, cooldownChecks int
		routeErr                                error
	)

	for _, op := range operations {
		if dispatchAttempts == dispatchLimit {
			break
		}

		if !operation.UsesAutomaticEffectNamespace(op.ID) || !op.ApplyNeedsReconciliation() || op.Status == operation.StatusRunning {
			continue
		}

		reconcile := op.Status.Terminal()

		action, ok := snapshot.AutomaticEffectFor(d, op, reconcile)
		if !ok {
			continue
		}

		if !reconcile && op.Intent.Action == operation.ActionNotify {
			if cooldownChecks == cooldownCheckLimit {
				continue
			}

			cooldownChecks++

			due, err := automaticNoticeDue(ctx, client, action, now)
			if err != nil {
				routeErr = errors.Join(routeErr, err)

				continue
			}

			if !due {
				continue
			}
		}

		binding := operation.AutomaticEffectBinding{
			OperationID: op.ID, RequestID: op.RequestID, Subject: op.Subject, Lineage: op.Lineage, IntentDigest: op.Intent.Digest(),
		}

		title, err := binding.RunName()
		if err != nil {
			return count, err
		}

		dispatchAttempts++

		if err := client.DispatchWorkflow(ctx, scan.Repository, operation.AutomaticEffectWorkflow, "gha", map[string]string{
			"operation_id": op.ID, "run_name": title,
		}); err != nil {
			routeErr = errors.Join(routeErr, fmt.Errorf("dispatch automatic effect %s: %w", op.ID, err))

			continue
		}

		count++
	}

	return count, routeErr
}

func automaticNoticeDue(ctx context.Context, client AutomaticDispatcher, action snapshot.PendingAction, now time.Time) (bool, error) {
	var issue struct {
		CreatedAt time.Time `json:"created_at"`
	}

	endpoint := fmt.Sprintf("repos/%s/issues/%d", action.Repository, action.Effect.IssueNumber)
	if err := client.Get(ctx, endpoint, &issue); err != nil {
		return false, fmt.Errorf("check automatic FYI cooldown: %w", err)
	}

	return !issue.CreatedAt.IsZero() && !now.Before(issue.CreatedAt.Add(24*time.Hour)), nil
}
