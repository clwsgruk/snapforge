package remediation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errRepairDependencies  = errors.New("repair agent and parity validators are required")
	errRepairBudgetOutcome = errors.New("repair iteration budget ended without a typed outcome")
)

const (
	// RepairStatsSchemaVersion identifies the public, price-free per-attempt
	// statistics artifact emitted beside the operation envelope.
	RepairStatsSchemaVersion = "snapforge-repair-stats-v1"
	defaultValidationReserve = 45 * time.Minute
)

// AttemptAgent produces one complete candidate in an isolated checkout.
type AttemptAgent interface {
	Remediate(context.Context, Input) (Result, error)
}

// RepairValidators preflights and runs the parity suite on an exact checkout.
type RepairValidators interface {
	Preflight(context.Context, []string) error
	Validate(context.Context, validation.Input) ([]validation.Result, error)
}

// RepairRequest binds one Actions repair run to its immutable finding, base and
// time budget. StartingIteration is the budget already used by earlier
// revisions; a new repair or operator retry starts at zero.
type RepairRequest struct {
	OperationID       string
	Run               operation.Run
	StartingIteration int
	Finding           harness.Finding
	Classification    harness.Classification
	BaseSHA           string
	FailedHeadSHA     string
	ContextRef        string
	Guidance          string
	WorkflowPath      string
	InitialPatchPath  string
	WorkspaceRoot     string
	OutputRoot        string
	Deadline          time.Time
	ValidationReserve time.Duration
	CandidatePath     string
	StatsPath         string
}

// RepairResult is a typed domain outcome, not a staging instruction. Only
// OutcomeValidated has Candidate and CandidatePath.
type RepairResult struct {
	Outcome         operation.Outcome
	RepairIteration int
	Reason          string
	Attempts        []RepairAttempt
	Candidate       *operation.RepairCandidate
	CandidatePath   string
	StatsPath       string
}

// RepairAttempt records one agent invocation without cost data or host paths.
type RepairAttempt struct {
	Iteration   int                        `json:"iteration"`
	Status      string                     `json:"status"`
	StartedAt   time.Time                  `json:"started_at"`
	CompletedAt time.Time                  `json:"completed_at"`
	Agent       operation.RepairAgentStats `json:"agent"`
	PatchDigest string                     `json:"patch_digest,omitempty"`
	Validators  []RepairValidatorStats     `json:"validators,omitempty"`
}

// RepairValidatorStats is the dashboard-safe subset of validator evidence.
// Detailed redacted logs are included only in a validated candidate bundle.
type RepairValidatorStats struct {
	ValidatorID              string               `json:"validator_id"`
	Status                   string               `json:"status"`
	Diagnostic               string               `json:"diagnostic,omitempty"`
	Architecture             string               `json:"architecture"`
	Commands                 []RepairCommandStats `json:"commands"`
	UnvalidatedArchitectures []string             `json:"unvalidated_architectures"`
}

// RepairCommandStats records command outcome without exposing a runner path.
type RepairCommandStats struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
}

// RepairStats is uploaded as public evidence for every accounted repair run.
type RepairStats struct {
	SchemaVersion   string            `json:"schema_version"`
	OperationID     string            `json:"operation_id"`
	BaseSHA         string            `json:"base_sha"`
	FailedHeadSHA   string            `json:"failed_head_sha,omitempty"`
	Outcome         operation.Outcome `json:"outcome"`
	RepairIteration int               `json:"repair_iteration"`
	Attempts        []RepairAttempt   `json:"attempts"`
}

// RepairLoop enforces the three-iteration shared repair/revision budget.
type RepairLoop struct {
	Agent      AttemptAgent
	Validators RepairValidators
	Now        func() time.Time
}

// Run executes agent/validation attempts until validation, exhaustion or the
// time budget stops the loop. Domain outcomes return nil error; infrastructure
// failures remain errors for the workflow's worker-error normalization.
func (l RepairLoop) Run(ctx context.Context, request RepairRequest) (RepairResult, error) {
	if err := validateRepairRequest(request); err != nil {
		return RepairResult{}, err
	}

	if l.Agent == nil || l.Validators == nil {
		return RepairResult{}, errRepairDependencies
	}

	if err := removeStaleCandidate(request.CandidatePath); err != nil {
		return RepairResult{}, err
	}

	if l.Now == nil {
		l.Now = time.Now
	}

	if request.ValidationReserve <= 0 {
		request.ValidationReserve = defaultValidationReserve
	}

	attempts := []RepairAttempt{}
	if !l.validationFits(request) {
		return l.complete(request, operation.OutcomeTimeBudgetExhausted, request.StartingIteration,
			"remaining time cannot fit another build and validation", attempts)
	}

	runContext, cancel := context.WithDeadline(ctx, request.Deadline)
	defer cancel()

	if err := l.Validators.Preflight(runContext, operation.RequiredRepairValidators()); err != nil {
		if deadlineExceeded(runContext, request.Deadline) {
			return l.complete(request, operation.OutcomeTimeBudgetExhausted, request.StartingIteration,
				"validator preflight reached the repair time budget", attempts)
		}

		return l.complete(request, operation.OutcomeValidatorUnavailable, request.StartingIteration,
			"required parity validation is unavailable", attempts)
	}

	var (
		previousPatch = request.InitialPatchPath
		diagnostics   []string
	)

	for iteration := request.StartingIteration + 1; iteration <= operation.MaxRepairIterations; iteration++ {
		if !l.validationFits(request) {
			return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration-1,
				"remaining time cannot fit another build and validation", attempts)
		}

		startedAt := l.Now().UTC()
		agentDeadline := request.Deadline.Add(-request.ValidationReserve)
		agentContext, cancelAgent := context.WithDeadline(runContext, agentDeadline)
		agentResult, err := l.Agent.Remediate(agentContext, Input{
			ExecutionID: request.OperationID, Finding: request.Finding, Classification: request.Classification,
			BaseSHA: request.BaseSHA, FailedHeadSHA: request.FailedHeadSHA, ContextRef: request.ContextRef, Guidance: request.Guidance,
			PreviousPatchPath: previousPatch, ValidatorDiagnostics: diagnostics,
		})
		agentExpired := errors.Is(agentContext.Err(), context.DeadlineExceeded)

		cancelAgent()

		if err != nil {
			if agentExpired || deadlineExceeded(runContext, request.Deadline) {
				finishedAt := l.Now().UTC()
				attempts = append(attempts, RepairAttempt{
					Iteration: iteration, Status: "unvalidated", StartedAt: startedAt, CompletedAt: finishedAt,
					Agent: operation.RepairAgentStats{RunnerSeconds: max(int64(finishedAt.Sub(startedAt)/time.Second), 0)},
				})

				return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
					"agent invocation reached the repair time budget", attempts)
			}

			return RepairResult{}, fmt.Errorf("invoke repair agent: %w", err)
		}

		attempt := RepairAttempt{
			Iteration: iteration, Status: "agent-completed", StartedAt: startedAt,
			Agent: operation.RepairAgentStats{
				Model: operation.Diagnostic(agentResult.Model), InputTokens: agentResult.InputTokens,
				OutputTokens: agentResult.OutputTokens, RunnerSeconds: agentResult.RunnerSeconds,
			},
		}

		if agentExpired || deadlineExceeded(runContext, request.Deadline) {
			attempt.Status = "unvalidated"
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
				"agent invocation reached the repair time budget", attempts)
		}

		switch agentResult.Status {
		case agent.ResultProviderRefusal:
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeProviderRefusal, iteration, "model provider refused the repair", attempts)
		case agent.ResultProviderUnavailable:
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeProviderUnavailable, iteration, "model provider is unavailable", attempts)
		}

		if agentResult.PatchPath == "" || agentResult.Status == agent.ResultNoChange {
			attempt.Status = "no-patch"
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeNoPatch, iteration, "agent produced no repository patch", attempts)
		}

		if !l.validationFits(request) {
			attempt.Status = "unvalidated"
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
				"remaining time cannot validate the candidate", attempts)
		}

		candidate, workspace, err := prepareCandidateTree(runContext, request, iteration, agentResult)
		if err != nil {
			if deadlineExceeded(runContext, request.Deadline) {
				attempt.Status = "unvalidated"
				attempts = append(attempts, attempt)

				return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
					"materializing the candidate reached the repair time budget", attempts)
			}

			return RepairResult{}, fmt.Errorf("prepare exact candidate tree: %w", err)
		}

		attempt.PatchDigest = candidate.PatchDigest
		validationOutput := filepath.Join(agentResult.OutputDirectory, fmt.Sprintf("validation-%d", iteration))
		results, validationErr := l.Validators.Validate(runContext, validation.Input{
			ExecutionID: fmt.Sprintf("%s-attempt-%d", request.OperationID, iteration), Repository: request.Finding.Repository,
			Workspace: workspace, BaseSHA: request.BaseSHA, OutputDir: validationOutput,
			TreeSHA: candidate.TreeSHA, PatchDigest: candidate.PatchDigest, PatchPath: filepath.Join(filepath.Dir(workspace), "candidate.patch"),
			Architecture: "amd64", RequiredValidators: operation.RequiredRepairValidators(), WorkflowPath: request.WorkflowPath,
		})
		removeCandidateWorktree(workspace)

		attempt.CompletedAt = l.Now().UTC()
		attempt.Validators = ValidatorStats(results)
		attempts = append(attempts, attempt)

		switch {
		case deadlineExceeded(runContext, request.Deadline):
			return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
				"candidate validation reached the repair time budget", attempts)
		case validationErr == nil:
			candidate.Results = results

			manifest, err := createRepairCandidate(candidate)
			if err != nil {
				return RepairResult{}, fmt.Errorf("bind validated candidate: %w", err)
			}

			attempts[len(attempts)-1].Status = "passed"
			result, err := l.complete(request, operation.OutcomeValidated, iteration,
				fmt.Sprintf("all parity validators passed for iteration %d", iteration), attempts)
			result.Candidate, result.CandidatePath = &manifest, request.CandidatePath

			return result, err
		case isValidationRejection(validationErr):
			attempts[len(attempts)-1].Status = "rejected"
			diagnostics = validationFeedback(results)
			previousPatch = agentResult.PatchPath

			if iteration == operation.MaxRepairIterations {
				return l.complete(request, operation.OutcomeValidationExhausted, iteration,
					validationFailureReason(results), attempts)
			}
		case isValidationUnavailable(validationErr, results):
			attempts[len(attempts)-1].Status = "unavailable"

			return l.complete(request, operation.OutcomeValidatorUnavailable, iteration,
				"required parity validation became unavailable", attempts)
		default:
			return RepairResult{}, fmt.Errorf("validate repair candidate: %w", validationErr)
		}
	}

	return RepairResult{}, errRepairBudgetOutcome
}

func (l RepairLoop) validationFits(request RepairRequest) bool {
	remaining := time.Until(request.Deadline)
	if l.Now != nil {
		remaining = request.Deadline.Sub(l.Now())
	}

	return remaining > request.ValidationReserve
}

func (l RepairLoop) complete(request RepairRequest, outcome operation.Outcome, iteration int, reason string, attempts []RepairAttempt) (RepairResult, error) {
	for index := range attempts {
		if attempts[index].CompletedAt.IsZero() {
			attempts[index].CompletedAt = l.Now().UTC()
		}
	}

	result := RepairResult{
		Outcome: outcome, RepairIteration: iteration, Reason: operation.Diagnostic(reason),
		Attempts: attempts, StatsPath: request.StatsPath,
	}

	stats := RepairStats{
		SchemaVersion: RepairStatsSchemaVersion, OperationID: request.OperationID, BaseSHA: request.BaseSHA, FailedHeadSHA: request.FailedHeadSHA,
		Outcome: outcome, RepairIteration: iteration, Attempts: attempts,
	}
	if err := writeRepairStats(request.StatsPath, stats); err != nil {
		return RepairResult{}, fmt.Errorf("write repair statistics: %w", err)
	}

	return result, nil
}
