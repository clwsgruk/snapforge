package repair

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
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

// Validators preflights and runs the parity suite on an exact checkout.
type Validators interface {
	Preflight(context.Context, []string) error
	Validate(context.Context, validation.Input) ([]validation.Result, error)
}

// LoopRequest binds one Actions repair run to its immutable finding, base and
// time budget. StartingIteration is the budget already used by earlier
// revisions; a new repair or operator retry starts at zero.
type LoopRequest struct {
	OperationID       string
	Run               operation.Run
	StartingIteration int
	Finding           observation.Finding
	Classification    observation.Classification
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
	PublicEvidenceDir string
}

// LoopResult is a typed domain outcome, not a staging instruction. Only
// OutcomeValidated has Candidate and CandidatePath.
type LoopResult struct {
	Outcome         operation.Outcome
	RepairIteration int
	Reason          string
	Attempts        []Attempt
	Candidate       *operation.RepairCandidate
	CandidatePath   string
	StatsPath       string
}

// Attempt records one agent invocation without cost data or host paths.
type Attempt struct {
	Iteration   int                         `json:"iteration"`
	Status      string                      `json:"status"`
	StartedAt   time.Time                   `json:"started_at"`
	CompletedAt time.Time                   `json:"completed_at"`
	Agent       operation.RepairAgentStats  `json:"agent"`
	PatchDigest string                      `json:"patch_digest,omitempty"`
	Validators  []validation.ValidatorStats `json:"validators,omitempty"`
}

// Stats is uploaded as public evidence for every accounted repair run.
type Stats struct {
	SchemaVersion   string            `json:"schema_version"`
	OperationID     string            `json:"operation_id"`
	BaseSHA         string            `json:"base_sha"`
	FailedHeadSHA   string            `json:"failed_head_sha,omitempty"`
	Outcome         operation.Outcome `json:"outcome"`
	RepairIteration int               `json:"repair_iteration"`
	Attempts        []Attempt         `json:"attempts"`
}

// Loop enforces the three-iteration shared repair/revision budget.
type Loop struct {
	Agent      AttemptAgent
	Validators Validators
	Now        func() time.Time
	StartPhase func(string) func() // Optional phase observer that returns a closure to finish reporting.
}

// Run executes agent/validation attempts until validation, exhaustion or the
// time budget stops the loop. Domain outcomes return nil error; infrastructure
// failures remain errors for the workflow's worker-error normalization.
func (l Loop) Run(ctx context.Context, request LoopRequest) (LoopResult, error) {
	if err := validateRepairRequest(request); err != nil {
		return LoopResult{}, err
	}

	if l.Agent == nil || l.Validators == nil {
		return LoopResult{}, errRepairDependencies
	}

	if err := removeStaleCandidate(request.CandidatePath); err != nil {
		return LoopResult{}, err
	}

	if l.Now == nil {
		l.Now = time.Now
	}

	if request.ValidationReserve <= 0 {
		request.ValidationReserve = defaultValidationReserve
	}

	attempts := []Attempt{}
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
		stopAgentPhase := l.startPhase("Run repair agent", iteration)
		agentResult, err := l.Agent.Remediate(agentContext, Input{
			ExecutionID: request.OperationID, Finding: request.Finding, Classification: request.Classification,
			BaseSHA: request.BaseSHA, FailedHeadSHA: request.FailedHeadSHA, ContextRef: request.ContextRef, Guidance: request.Guidance,
			PreviousPatchPath: previousPatch, ValidatorDiagnostics: diagnostics,
		})

		stopAgentPhase()

		agentExpired := errors.Is(agentContext.Err(), context.DeadlineExceeded)

		cancelAgent()

		if evidenceErr := writeRoundActivity(request.PublicEvidenceDir, iteration, agentResult, err); evidenceErr != nil {
			return LoopResult{}, evidenceErr
		}

		if errors.Is(err, agent.ErrProviderOutputCredential) && isInlineRepair(request.Run.Workflow) {
			attempts = append(attempts, Attempt{Iteration: iteration, Status: "withheld", StartedAt: startedAt})

			return l.complete(request, operation.OutcomeRepairEvidenceWithheld, iteration, "Agent output contained the private provider key", attempts)
		}

		if err != nil {
			if agentExpired || deadlineExceeded(runContext, request.Deadline) {
				finishedAt := l.Now().UTC()
				attempts = append(attempts, Attempt{
					Iteration: iteration, Status: "unvalidated", StartedAt: startedAt, CompletedAt: finishedAt,
					Agent: operation.RepairAgentStats{RunnerSeconds: max(int64(finishedAt.Sub(startedAt)/time.Second), 0)},
				})

				return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
					"agent invocation reached the repair time budget", attempts)
			}

			return LoopResult{}, fmt.Errorf("invoke repair agent: %w", err)
		}

		attempt := Attempt{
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
		if errors.Is(err, errPrivateRepairPatch) {
			attempt.Status = "withheld"
			attempts = append(attempts, attempt)

			return l.complete(request, operation.OutcomeRepairEvidenceWithheld, iteration,
				"The exact candidate patch could not be published safely", attempts)
		}

		if err != nil {
			if deadlineExceeded(runContext, request.Deadline) {
				attempt.Status = "unvalidated"
				attempts = append(attempts, attempt)

				return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
					"materializing the candidate reached the repair time budget", attempts)
			}

			return LoopResult{}, fmt.Errorf("prepare exact candidate tree: %w", err)
		}

		attempt.PatchDigest = candidate.PatchDigest
		validationOutput := filepath.Join(agentResult.OutputDirectory, fmt.Sprintf("validation-%d", iteration))
		stopValidationPhase := l.startPhase("Validate candidate", iteration)
		results, validationErr := l.Validators.Validate(runContext, validation.Input{
			ExecutionID: fmt.Sprintf("%s-attempt-%d", request.OperationID, iteration), Repository: request.Finding.Repository,
			Workspace: workspace, BaseSHA: request.BaseSHA, OutputDir: validationOutput,
			TreeSHA: candidate.TreeSHA, PatchDigest: candidate.PatchDigest, PatchPath: filepath.Join(filepath.Dir(workspace), "candidate.patch"),
			Architecture: "amd64", RequiredValidators: operation.RequiredRepairValidators(), WorkflowPath: request.WorkflowPath,
		})

		stopValidationPhase()
		removeCandidateWorktree(workspace)

		if err := writeRoundValidation(request.PublicEvidenceDir, iteration, results, validationErr); err != nil {
			return LoopResult{}, err
		}

		attempt.CompletedAt = l.Now().UTC()
		attempt.Validators = validation.PublicStats(results)
		attempts = append(attempts, attempt)

		switch {
		case deadlineExceeded(runContext, request.Deadline):
			return l.complete(request, operation.OutcomeTimeBudgetExhausted, iteration,
				"candidate validation reached the repair time budget", attempts)
		case validationErr == nil:
			candidate.Results = results

			manifest, err := createRepairCandidate(candidate)
			if err != nil {
				return LoopResult{}, fmt.Errorf("bind validated candidate: %w", err)
			}

			attempts[len(attempts)-1].Status = "passed"
			result, err := l.complete(request, operation.OutcomeValidated, iteration,
				fmt.Sprintf("all parity validators passed for iteration %d", iteration), attempts)
			result.Candidate, result.CandidatePath = &manifest, request.CandidatePath

			return result, err
		case isValidationRejection(validationErr):
			attempts[len(attempts)-1].Status = "rejected"

			if err := writeRejectedPatch(request.PublicEvidenceDir, iteration, candidate.Patch); err != nil {
				return LoopResult{}, err
			}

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
			return LoopResult{}, fmt.Errorf("validate repair candidate: %w", validationErr)
		}
	}

	return LoopResult{}, errRepairBudgetOutcome
}

func (l Loop) startPhase(name string, iteration int) func() {
	if l.StartPhase == nil {
		return func() {}
	}

	return l.StartPhase(fmt.Sprintf("%s · iteration %d", name, iteration))
}

func (l Loop) validationFits(request LoopRequest) bool {
	remaining := time.Until(request.Deadline)
	if l.Now != nil {
		remaining = request.Deadline.Sub(l.Now())
	}

	return remaining > request.ValidationReserve
}

func (l Loop) complete(request LoopRequest, outcome operation.Outcome, iteration int, reason string, attempts []Attempt) (LoopResult, error) {
	for index := range attempts {
		if attempts[index].CompletedAt.IsZero() {
			attempts[index].CompletedAt = l.Now().UTC()
		}
	}

	result := LoopResult{
		Outcome: outcome, RepairIteration: iteration, Reason: operation.Diagnostic(reason),
		Attempts: attempts, StatsPath: request.StatsPath,
	}

	stats := Stats{
		SchemaVersion: RepairStatsSchemaVersion, OperationID: request.OperationID, BaseSHA: request.BaseSHA, FailedHeadSHA: request.FailedHeadSHA,
		Outcome: outcome, RepairIteration: iteration, Attempts: attempts,
	}
	if err := writeRepairStats(request.StatsPath, stats); err != nil {
		return LoopResult{}, fmt.Errorf("write repair statistics: %w", err)
	}

	return result, nil
}
