package repair

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
)

var (
	errRepairDependencies  = errors.New("repair agent and parity validators are required")
	errRepairBudgetOutcome = errors.New("repair iteration budget ended without a typed outcome")
)

const (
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
		return completeLoop(operation.OutcomeTimeBudgetExhausted, request.StartingIteration,
			"remaining time cannot fit another build and validation", attempts), nil
	}

	runContext, cancel := context.WithDeadline(ctx, request.Deadline)
	defer cancel()

	if err := l.Validators.Preflight(runContext, operation.RequiredRepairValidators()); err != nil {
		if errors.Is(err, context.Canceled) {
			return LoopResult{}, err
		}

		if deadlineExceeded(runContext, request.Deadline) {
			return completeLoop(operation.OutcomeTimeBudgetExhausted, request.StartingIteration,
				"validator preflight reached the repair time budget", attempts), nil
		}

		return completeLoop(operation.OutcomeValidatorUnavailable, request.StartingIteration,
			"required parity validation is unavailable", attempts), nil
	}

	return l.runAttempts(runContext, request)
}

func (l Loop) runAttempts(ctx context.Context, request LoopRequest) (LoopResult, error) {
	attempts := []Attempt{}
	input := Input{
		ExecutionID:       request.OperationID,
		Finding:           request.Finding,
		Classification:    request.Classification,
		BaseSHA:           request.BaseSHA,
		FailedHeadSHA:     request.FailedHeadSHA,
		ContextRef:        request.ContextRef,
		Guidance:          request.Guidance,
		PreviousPatchPath: request.InitialPatchPath,
	}

	for iteration := request.StartingIteration + 1; iteration <= operation.MaxRepairIterations; iteration++ {
		if !l.validationFits(request) {
			return completeLoop(operation.OutcomeTimeBudgetExhausted, iteration-1,
				"remaining time cannot fit another build and validation", attempts), nil
		}

		input.Iteration = iteration

		round, err := l.runIteration(ctx, request, input, iteration)
		if err != nil {
			return LoopResult{}, err
		}

		attempts = append(attempts, round.attempt)
		if round.retryPatch != "" {
			input.PreviousPatchPath = round.retryPatch
			input.ValidatorDiagnostics = round.diagnostics

			continue
		}

		result := completeLoop(round.outcome, iteration, round.reason, attempts)
		if round.candidate != nil {
			result.Candidate, result.CandidatePath = round.candidate, request.CandidatePath
		}

		return result, nil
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

func completeLoop(outcome operation.Outcome, iteration int, reason string, attempts []Attempt) LoopResult {
	return LoopResult{
		Outcome: outcome, RepairIteration: iteration, Reason: operation.Diagnostic(reason),
		Attempts: attempts,
	}
}
