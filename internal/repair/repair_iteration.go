package repair

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
)

// A retryable rejection supplies a patch and diagnostics for the next agent run.
// Every other completed iteration carries a terminal outcome.
type repairIteration struct {
	attempt     Attempt
	outcome     operation.Outcome
	reason      string
	candidate   *operation.RepairCandidate
	retryPatch  string
	diagnostics []string
}

func (r *repairIteration) stop(status string, outcome operation.Outcome, reason string) {
	r.attempt.Status = status
	r.outcome = outcome
	r.reason = reason
}

func (l Loop) runIteration(
	ctx context.Context,
	request LoopRequest,
	input Input,
	iteration int,
) (repairIteration, error) {
	round := repairIteration{attempt: Attempt{Iteration: iteration, StartedAt: l.Now().UTC()}}

	result, err := l.runAgentPhase(ctx, request, input, &round)
	if err == nil && round.outcome == "" {
		err = l.validateIteration(ctx, request, result, &round)
	}

	if err == nil && request.PublicEvidenceDir != "" && result.PatchPath != "" {
		err = round.retainUnvalidatedPatch(request.PublicEvidenceDir, result.PatchPath)
	}

	if err == nil && round.attempt.CompletedAt.IsZero() {
		round.attempt.CompletedAt = l.Now().UTC()
	}

	return round, err
}

func (l Loop) runAgentPhase(
	ctx context.Context,
	request LoopRequest,
	input Input,
	round *repairIteration,
) (Result, error) {
	agentDeadline := request.Deadline.Add(-request.ValidationReserve)
	agentContext, cancel := context.WithDeadline(ctx, agentDeadline)
	stopPhase := l.startPhase("Run repair agent", round.attempt.Iteration)
	result, err := l.Agent.Remediate(agentContext, input)

	stopPhase()

	expired := errors.Is(agentContext.Err(), context.DeadlineExceeded)

	cancel()

	evidenceErr := writeRoundActivity(
		request.PublicEvidenceDir,
		round.attempt.Iteration,
		result,
		err,
	)
	if evidenceErr != nil {
		return Result{}, evidenceErr
	}

	if errors.Is(err, agent.ErrProviderOutputCredential) {
		round.stop("withheld", operation.OutcomeRepairEvidenceWithheld, "Agent output contained the private provider key")

		return result, nil
	}

	const agentTimeout = "agent invocation reached the repair time budget"

	if err != nil {
		if !expired && !deadlineExceeded(ctx, request.Deadline) {
			return Result{}, fmt.Errorf("invoke repair agent: %w", err)
		}

		round.attempt.CompletedAt = l.Now().UTC()
		elapsed := round.attempt.CompletedAt.Sub(round.attempt.StartedAt)
		round.attempt.Agent.RunnerSeconds = max(int64(elapsed/time.Second), 0)
		round.stop("unvalidated", operation.OutcomeTimeBudgetExhausted, agentTimeout)

		return result, nil
	}

	round.attempt.Agent = operation.RepairAgentStats{
		Model:         operation.Diagnostic(result.Model),
		InputTokens:   result.InputTokens,
		OutputTokens:  result.OutputTokens,
		RunnerSeconds: result.RunnerSeconds,
	}
	round.attempt.Status = "agent-completed"

	switch {
	case expired || deadlineExceeded(ctx, request.Deadline):
		round.stop("unvalidated", operation.OutcomeTimeBudgetExhausted, agentTimeout)
	case result.Status == agent.ResultProviderRefusal:
		round.stop("agent-completed", operation.OutcomeProviderRefusal, "model provider refused the repair")
	case result.Status == agent.ResultProviderUnavailable:
		round.stop("agent-completed", operation.OutcomeProviderUnavailable, "model provider is unavailable")
	case result.Status == agent.ResultNoChange && result.PatchPath == "":
		round.stop("no-change", operation.OutcomeNoChange, operation.Diagnostic(result.Summary))
	case result.Status == agent.ResultNoChange:
		round.stop("no-patch", operation.OutcomeNoPatch, "agent reported no change but the checkout contains edits")
	case result.PatchPath == "":
		round.stop("no-patch", operation.OutcomeNoPatch, "agent produced no repository patch")
	case !l.validationFits(request):
		round.stop("unvalidated", operation.OutcomeTimeBudgetExhausted, "remaining time cannot validate the candidate")
	}

	return result, nil
}

func (l Loop) validateIteration(
	ctx context.Context,
	request LoopRequest,
	result Result,
	round *repairIteration,
) error {
	iteration := round.attempt.Iteration

	candidate, workspace, err := prepareCandidateTree(ctx, request, iteration, result)
	if errors.Is(err, errPrivateRepairPatch) {
		round.stop("withheld", operation.OutcomeRepairEvidenceWithheld,
			"The exact candidate patch could not be published safely")

		return nil
	}

	if err != nil {
		if !deadlineExceeded(ctx, request.Deadline) {
			return fmt.Errorf("prepare exact candidate tree: %w", err)
		}

		round.stop("unvalidated", operation.OutcomeTimeBudgetExhausted,
			"materializing the candidate reached the repair time budget")

		return nil
	}

	round.attempt.PatchDigest = candidate.PatchDigest
	stopPhase := l.startPhase("Validate candidate", iteration)
	results, validationErr := l.Validators.Validate(ctx, validation.Input{
		ExecutionID:        fmt.Sprintf("%s-attempt-%d", request.OperationID, iteration),
		Repository:         request.Finding.Repository,
		Workspace:          workspace,
		BaseSHA:            request.BaseSHA,
		OutputDir:          filepath.Join(result.OutputDirectory, fmt.Sprintf("validation-%d", iteration)),
		TreeSHA:            candidate.TreeSHA,
		PatchDigest:        candidate.PatchDigest,
		PatchPath:          filepath.Join(filepath.Dir(workspace), "candidate.patch"),
		Architecture:       "amd64",
		RequiredValidators: operation.RequiredRepairValidators(),
		WorkflowPath:       request.WorkflowPath,
	})

	stopPhase()
	removeCandidateWorktree(workspace)

	expired := deadlineExceeded(ctx, request.Deadline)
	if err := writeRoundValidation(request.PublicEvidenceDir, iteration, results, validationErr != nil || expired); err != nil {
		return err
	}

	round.attempt.CompletedAt = l.Now().UTC()
	round.attempt.Validators = validation.PublicStats(results)

	if expired {
		round.stop("agent-completed", operation.OutcomeTimeBudgetExhausted,
			"candidate validation reached the repair time budget")

		return nil
	}

	candidate.Results = results

	return round.finishValidation(candidate, validationErr)
}

func (r *repairIteration) finishValidation(candidate candidateInput, validationErr error) error {
	switch {
	case validationErr == nil:
		manifest, err := createRepairCandidate(candidate)
		if err != nil {
			return fmt.Errorf("bind validated candidate: %w", err)
		}

		r.candidate = &manifest
		r.stop("passed", operation.OutcomeValidated,
			fmt.Sprintf("all parity validators passed for iteration %d", candidate.Iteration))
	case isValidationRejection(validationErr):
		r.attempt.Status = "rejected"
		r.diagnostics = validationFeedback(candidate.Results)

		if candidate.Iteration == operation.MaxRepairIterations {
			r.stop("rejected", operation.OutcomeValidationExhausted, validationFailureReason(candidate.Results))

			return nil
		}

		r.retryPatch = candidate.Agent.PatchPath
	case isValidationUnavailable(validationErr, candidate.Results):
		r.stop("unavailable", operation.OutcomeValidatorUnavailable, "required parity validation became unavailable")
	default:
		return fmt.Errorf("validate repair candidate: %w", validationErr)
	}

	return nil
}
