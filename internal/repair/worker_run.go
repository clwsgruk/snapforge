package repair

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// ErrWorkerConfiguration reports invalid repair run options.
var ErrWorkerConfiguration = errors.New("invalid repair configuration")

// WorkerOptions describes the repair run's paths, agent and time budget.
type WorkerOptions struct {
	WorkspaceRoot, OutputRoot, OutputPath string
	CandidatePath, RevisionPatch          string
	AgentImage, CredentialDirectory       string
	PublicEvidenceDir                     string
	Validators                            Validators
	Deadline                              string
	TimeBudget, ValidationReserve         time.Duration
	Now                                   func() time.Time // Optional clock for deterministic runs.
	Log                                   io.Writer        // Optional Actions phase logging.
}

// RunWorker checks out the admitted base, runs repair and writes its envelope.
func RunWorker(ctx context.Context, request Request, options WorkerOptions) error {
	now := options.Now
	if now == nil {
		now = time.Now
	}

	// Preserve a public-safe cause when the worker cannot finish the loop.
	fail := func(cause error, reason string) error {
		if ctx.Err() != nil {
			return cause
		}

		return errors.Join(cause, writeRepairResult(request, LoopResult{
			Outcome: operation.OutcomeWorkerError, RepairIteration: request.RepairIteration, Reason: reason,
		}, options.OutputPath, now()))
	}
	if err := revisionPatchError(request.RepairIteration, options.RevisionPatch); err != nil {
		return fail(err, "Snapforge could not start the repair because "+err.Error()+".")
	}

	deadline, err := repairDeadline(options.Deadline, options.TimeBudget, now())
	if err != nil {
		return fail(err, "Snapforge could not start the repair because the deadline was invalid.")
	}

	if options.ValidationReserve <= 0 {
		return fail(fmt.Errorf("%w: --validation-reserve must be positive", ErrWorkerConfiguration), "Snapforge could not start the repair because no time was reserved for validation.")
	}

	checkoutDeadline := deadline.Add(-options.ValidationReserve)

	setupContext, cancel := context.WithDeadline(ctx, checkoutDeadline)
	defer cancel()

	finishSetupTimeout := func() error {
		return writeRepairResult(request, LoopResult{
			Outcome: operation.OutcomeTimeBudgetExhausted, RepairIteration: request.RepairIteration,
			Reason: "remaining time cannot complete checkout and validation",
		}, options.OutputPath, now())
	}
	if !now().Before(checkoutDeadline) {
		return finishSetupTimeout()
	}

	if request.BaseSHA == "" {
		return fail(ErrInvalidReservation, "The repair request did not identify the repository commit to check out.")
	}

	workspace := filepath.Join(options.WorkspaceRoot, request.OperationID)
	if err := prepareRepairCheckout(setupContext, request.Finding.Repository, request.BaseSHA, workspace); err != nil {
		if errors.Is(setupContext.Err(), context.DeadlineExceeded) {
			return finishSetupTimeout()
		}

		return fail(err, "Snapforge could not prepare the repository checkout. The repair agent did not start.")
	}

	result, err := runWorkerLoop(ctx, request, options, deadline)
	if err != nil {
		if errors.Is(err, errInvalidRepairLoopRequest) {
			return fail(err, "Snapforge rejected the repair request before starting the agent. The workflow log identifies the invalid input.")
		}

		if diagnostic := agent.ResultDiagnostic(err); diagnostic != "" {
			return fail(err, diagnostic)
		}

		if stage := agent.FailureStage(err); stage != "" {
			return fail(err, "The repair agent failed at "+stage+".")
		}

		return err
	}

	return writeRepairResult(request, result, options.OutputPath, now())
}

func runWorkerLoop(ctx context.Context, request Request, options WorkerOptions, deadline time.Time) (LoopResult, error) {
	outputDirectory := filepath.Join(options.OutputRoot, request.OperationID)
	if err := os.MkdirAll(outputDirectory, 0o750); err != nil {
		return LoopResult{}, fmt.Errorf("create repair output: %w", err)
	}

	profile, err := agent.NewOpenCodeProfile(options.AgentImage, options.CredentialDirectory, 0)
	if err != nil {
		return LoopResult{}, err
	}

	var audit *agent.EvidenceRecorder
	if options.PublicEvidenceDir != "" {
		audit = &agent.EvidenceRecorder{Directory: options.PublicEvidenceDir}
	}

	runner := AgentRemediator{
		Runner: agent.Docker{Evidence: audit}, Profile: profile, WorkspaceRoot: options.WorkspaceRoot, OutputRoot: options.OutputRoot,
	}
	loop := Loop{
		Agent: runner, Validators: options.Validators, Now: options.Now,
		StartPhase: func(title string) func() {
			if options.Log == nil {
				return func() {}
			}

			closeGroup, _ := workerprocess.StartGitHubGroup(options.Log, title) // Logging must never change a repair outcome.

			return closeGroup
		},
	}

	return loop.Run(ctx, LoopRequest{
		OperationID: request.OperationID, Run: request.Run, StartingIteration: request.RepairIteration,
		Finding: request.Finding, Classification: request.Classification, BaseSHA: request.BaseSHA, FailedHeadSHA: request.FailedHeadSHA,
		ContextRef: request.ContextRef, Guidance: request.Guidance, WorkflowPath: request.WorkflowPath,
		WorkspaceRoot: options.WorkspaceRoot, OutputRoot: options.OutputRoot,
		InitialPatchPath: options.RevisionPatch,
		Deadline:         deadline, ValidationReserve: options.ValidationReserve, CandidatePath: options.CandidatePath,
		PublicEvidenceDir: options.PublicEvidenceDir,
	})
}

func writeRepairResult(request Request, result LoopResult, outputPath string, occurredAt time.Time) error {
	envelope, err := newRepairEnvelope(request, result, occurredAt)
	if err != nil {
		return err
	}

	_, err = workerprocess.WriteEnvelope(outputPath, envelope)

	return err
}

func repairDeadline(value string, budget time.Duration, now time.Time) (time.Time, error) {
	if value != "" {
		deadline, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse repair deadline: %w", err)
		}

		return deadline, nil
	}

	if budget <= 0 {
		return time.Time{}, fmt.Errorf("%w: time budget must be positive", ErrWorkerConfiguration)
	}

	return now.Add(budget), nil
}
