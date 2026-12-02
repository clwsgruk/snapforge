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
	WorkspaceRoot, OutputRoot, OutputPath   string
	CandidatePath, StatsPath, RevisionPatch string
	AgentImage, CredentialDirectory         string
	PublicEvidenceDir                       string
	Validators                              Validators
	Deadline                                string
	TimeBudget, ValidationReserve           time.Duration
	Now                                     func() time.Time // Optional clock for deterministic runs.
	Log                                     io.Writer        // Optional Actions phase logging.
}

// RunWorker checks out the admitted base, runs repair and writes its envelope.
func RunWorker(ctx context.Context, request Request, options WorkerOptions) error {
	now := options.Now
	if now == nil {
		now = time.Now
	}

	deadline, err := repairDeadline(options.Deadline, options.TimeBudget, now())
	if err != nil {
		return err
	}

	if options.ValidationReserve <= 0 {
		return fmt.Errorf("%w: --validation-reserve must be positive", ErrWorkerConfiguration)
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
		return ErrInvalidReservation
	}

	workspace := filepath.Join(options.WorkspaceRoot, request.OperationID)
	if err := prepareRepairCheckout(setupContext, request.Finding.Repository, request.BaseSHA, workspace); err != nil {
		if errors.Is(setupContext.Err(), context.DeadlineExceeded) {
			return finishSetupTimeout()
		}

		return err
	}

	result, err := runWorkerLoop(ctx, request, options, deadline)
	if err != nil {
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

	runner := AgentRemediator{
		Runner: agent.Docker{}, Profile: profile, WorkspaceRoot: options.WorkspaceRoot, OutputRoot: options.OutputRoot,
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
		Deadline:         deadline, ValidationReserve: options.ValidationReserve, CandidatePath: options.CandidatePath, StatsPath: options.StatsPath,
		PublicEvidenceDir: options.PublicEvidenceDir,
	})
}

func writeRepairResult(request Request, result LoopResult, outputPath string, occurredAt time.Time) error {
	envelope, err := newRepairEnvelope(request, result, occurredAt)
	if err != nil {
		return err
	}

	return workerprocess.WriteEnvelope(outputPath, envelope)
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
