package action

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// OperatorWorkflow produces the operator decision and its effect result.
const OperatorWorkflow = "decision.yml"

// DecisionInput is the operator App's complete dispatch intent. Target
// coordinates are recovered from the verified data head.
type DecisionInput struct {
	RequestID       string
	Action          operation.Action
	SubjectID       string
	ExpectedBinding string
	Actor           string
	Guidance        string
}

// EvaluateDispatch binds and evaluates the App's compact request.
func EvaluateDispatch(dashboard databranch.Dashboard, input DecisionInput, run operation.Run, now time.Time) (operation.Envelope, error) {
	if input.Action == operation.ActionRevise && strings.TrimSpace(input.Guidance) == "" {
		return operation.Envelope{}, errInvalidDecision
	}

	id, err := operation.IDForRequest(operation.KindDecision, input.RequestID)
	if err != nil {
		return operation.Envelope{}, err
	}

	request := DecisionRequest{
		OperationID: id, RequestID: input.RequestID, Action: input.Action, SubjectID: input.SubjectID,
		ExpectedBinding: input.ExpectedBinding, Actor: input.Actor, Guidance: input.Guidance, Run: run, OccurredAt: now,
	}
	request.Subject, request.Lineage = decisionTarget(dashboard, request)

	return Evaluate(dashboard, request)
}

func decisionTarget(dashboard databranch.Dashboard, request DecisionRequest) (operation.Subject, operation.Lineage) {
	for _, item := range dashboard.Operations {
		if item.ID == request.OperationID && item.Kind == operation.KindDecision {
			return item.Subject, item.Lineage
		}

		if request.Action.RepairReview() && request.ExpectedBinding == "" && item.ID == request.SubjectID && item.Kind == operation.KindRepair {
			return item.Subject, operation.Lineage{RetryOf: item.ID}
		}
	}

	for _, item := range dashboard.PendingActions {
		if item.ID == request.SubjectID {
			return operation.Subject{
				Repository: item.Repository, FindingID: item.FindingID, ProposalID: item.ProposalID, ActionID: item.ID,
			}, operation.Lineage{ParentOperationID: item.OperationID}
		}
	}

	return operation.Subject{}, operation.Lineage{}
}

// CredentialScope identifies the target credential required by a validated effect.
type CredentialScope string

const (
	// WorkflowCredential authorizes enabling, rerunning or cancelling a target workflow.
	WorkflowCredential CredentialScope = "workflow"
	// ContributionCredential authorizes FYI comments and approved pull requests.
	ContributionCredential CredentialScope = "contribution"
)

// ClaimCredentialScope uses the same owner and intent checks as execution.
// Callers must supply a verified dashboard and trusted producing run.
func ClaimCredentialScope(dashboard databranch.Dashboard, id string, run operation.Run, now time.Time) (CredentialScope, error) {
	_, request, err := effectClaim(dashboard, id, run, now)
	if err != nil {
		return "", err
	}

	switch request.Action {
	case operation.ActionEnable, operation.ActionRerun, operation.ActionCancel:
		return WorkflowCredential, nil
	case operation.ActionNotify, operation.ActionApprove:
		return ContributionCredential, nil
	default:
		return "", fmt.Errorf("%w: unsupported credential scope for %s", errInvalidRequest, request.Action)
	}
}

// ClaimTarget supplies the scoped target API and the contribution CLI used for approved PRs.
type ClaimTarget struct {
	GitHub         GitHub
	PullRequestCLI github.RepositoryCLI
}

// ExecuteClaim performs a committed effect for its owning workflow. A later
// attempt can reconcile live evidence of a write by the original attempt.
func ExecuteClaim(ctx context.Context, dashboard databranch.Dashboard, id string, run operation.Run, target ClaimTarget,
	refresh func(context.Context) (databranch.Dashboard, error), now func() time.Time,
) (operation.Envelope, error) {
	reservation, request, err := effectClaim(dashboard, id, run, now())
	if err != nil {
		return operation.Envelope{}, err
	}

	if reservation.Status.Terminal() && !reservation.ApplyNeedsReconciliation() {
		event := result(request, reservation.Outcome, reservation.Reason, reservation.OperatorRetryAllowed)
		event.Receipt = projectedReceipt(reservation.Receipts)

		return event, nil
	}

	dependencies := effectClients{}

	if target.GitHub != nil {
		check := func(ctx context.Context) error {
			return recheckEffectClaim(ctx, request, refresh, now)
		}

		dependencies.GitHub = guardedEffectGitHub{GitHub: target.GitHub, beforeWrite: check}
		if request.Action == operation.ActionApprove && target.PullRequestCLI.AuthToken != "" {
			dependencies.PullRequests = &GitHubPullRequests{BeforeSubmit: check, cli: target.PullRequestCLI}
		}
	}

	if run.Workflow == OperatorWorkflow {
		event, err := executeOperatorClaim(ctx, dashboard, reservation, request, dependencies)

		return refusedWriteResult(request, event, err)
	}

	event, err := executeMonitorClaim(ctx, dashboard, reservation, request, dependencies)

	return refusedWriteResult(request, event, err)
}

func effectClaim(dashboard databranch.Dashboard, id string, run operation.Run, now time.Time) (databranch.Operation, Request, error) {
	var item databranch.Operation

	for _, candidate := range dashboard.Operations {
		if candidate.ID == id {
			item = candidate

			break
		}
	}

	if item.Kind != operation.KindApply || !item.Owner.Authorizes(run) || item.Owner.Validate() != nil || item.Intent == nil {
		return databranch.Operation{}, Request{}, fmt.Errorf("%w: no committed effect owned by this workflow run", errInvalidRequest)
	}

	request := Request{
		OperationID: id, RequestID: item.RequestID, Action: item.Intent.Action, SubjectID: item.Intent.SubjectID,
		ExpectedBinding: item.Intent.ExpectedBinding, Subject: item.Subject, Lineage: item.Lineage,
		Run: run, OccurredAt: now.UTC(),
	}

	switch run.Workflow {
	case OperatorWorkflow:
		request.Actor = operation.OperatorActor

		expectedID, err := operation.IDForRequest(operation.KindApply, item.RequestID)
		if err != nil || id != expectedID || now.IsZero() || item.Intent.Validate(operation.KindApply) != nil {
			return databranch.Operation{}, Request{}, errInvalidRequest
		}
	case operation.MonitorWorkflow:
		expectedID, requestID := item.Subject.AutomaticEffectIDs(request.Action, item.RequestID)
		if item.ID != expectedID || item.RequestID != requestID || !operation.AutomaticEffectAction(request.Action) ||
			item.Intent.SubjectID != item.Subject.ActionID || item.Intent.GuidanceDigest != "" {
			return databranch.Operation{}, Request{}, errInvalidRequest
		}

		request.Actor = operation.AutomaticRepairActor
	default:
		return databranch.Operation{}, Request{}, errInvalidRequest
	}

	return item, request, nil
}

func executeMonitorClaim(ctx context.Context, dashboard databranch.Dashboard, reservation databranch.Operation,
	request Request, dependencies effectClients,
) (operation.Envelope, error) {
	reconcile := !freshEffectClaim(reservation, request.Run)

	action, eligible := databranch.AutomaticEffectFor(dashboard, reservation, reconcile)
	if !eligible && reconcile {
		return operation.Envelope{}, errUnobservedEffect
	}

	if !eligible {
		return result(request, operation.OutcomeStaleBinding, "stale binding: the latest scan no longer authorizes the effect", false), nil
	}

	if reconcile {
		return reconcileEffect(ctx, dependencies, request, action, reservation.CreatedAt)
	}

	if !action.ExpiresAt.IsZero() && !request.OccurredAt.Before(action.ExpiresAt) {
		return result(request, operation.OutcomeExpired, "automatic action expired before execution", false), nil
	}

	if dependencies.GitHub == nil {
		return result(request, operation.OutcomeSkippedNoWriteCredential, "skipped: no write credential", false), nil
	}

	return executeWorkflowEffect(ctx, dependencies.GitHub, request, action)
}

func executeWorkflowEffect(ctx context.Context, github GitHub, request Request, action databranch.PendingAction) (operation.Envelope, error) {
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

func refusedWriteResult(request Request, event operation.Envelope, err error) (operation.Envelope, error) {
	switch {
	case errors.Is(err, ErrApprovalNoLongerCurrent):
		return result(request, operation.OutcomeStaleBinding, "claim or action changed before the write", false), nil
	case errors.Is(err, ErrApprovalExpired):
		return result(request, operation.OutcomeExpired, "action expired before the write", false), nil
	default:
		return event, err
	}
}

func freshEffectClaim(item databranch.Operation, run operation.Run) bool {
	return item.Owner.Run.Attempt == run.Attempt && item.Status == operation.StatusPending
}

func recheckEffectClaim(ctx context.Context, original Request,
	refresh func(context.Context) (databranch.Dashboard, error), now func() time.Time,
) error {
	dashboard, err := refresh(ctx)
	if err != nil {
		return err
	}

	run := original.Run
	item, request, err := effectClaim(dashboard, original.OperationID, run, now())
	// Only the time of the check may change after target reads.
	original.OccurredAt = request.OccurredAt
	if err != nil || request != original || !freshEffectClaim(item, run) {
		return ErrApprovalNoLongerCurrent
	}

	if run.Workflow == OperatorWorkflow {
		_, outcome, _ := authorize(dashboard, request, false)
		if outcome == operation.OutcomeExpired {
			return ErrApprovalExpired
		}

		if outcome != "" {
			return ErrApprovalNoLongerCurrent
		}

		return nil
	}

	action, eligible := databranch.AutomaticEffectFor(dashboard, item, false)
	if !eligible || (!action.ExpiresAt.IsZero() && !request.OccurredAt.Before(action.ExpiresAt)) {
		return ErrApprovalNoLongerCurrent
	}

	return nil
}

type guardedEffectGitHub struct {
	GitHub
	beforeWrite func(context.Context) error
}

func (g guardedEffectGitHub) Do(ctx context.Context, method, path string, body any) error {
	if err := g.beforeWrite(ctx); err != nil {
		return err
	}

	return g.GitHub.Do(ctx, method, path, body)
}

// WriteClaimResult writes one terminal result and its trusted job handoff.
func WriteClaimResult(event operation.Envelope, envelopePath, githubOutput string) error {
	digest, err := workerprocess.WriteEnvelope(envelopePath, event)
	if err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(githubOutput, map[string]string{
		"operation-id": event.OperationID, "event-id": event.EventID, "outcome": string(event.Outcome),
		"payload-digest": digest, "producer-attempt": strconv.Itoa(event.Run.Attempt),
	})
}
