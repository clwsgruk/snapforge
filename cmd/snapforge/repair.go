package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newRepairCommand(dependencies workerDependencies) *cobra.Command {
	var (
		requestPath       string
		workspaceRoot     string
		outputRoot        string
		candidatePath     string
		statsPath         string
		outputPath        string
		inputPath         string
		agentImage        string
		agentProvider     string
		agentNetwork      string
		agentProxy        string
		deadlineValue     string
		timeBudget        time.Duration
		validationReserve time.Duration
		stepOutcome       string
		revisionPatch     string
		normalize         bool
		admit             bool
	)

	command := &cobra.Command{
		Use:   "repair",
		Short: "Run the bounded agent repair loop for a finding",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			data, err := readWorkerFile(requestPath, operation.MaxEnvelopeBytes)
			if err != nil {
				return fmt.Errorf("read repair request: %w", err)
			}

			request, err := decodeRepairCommandRequest(data)
			if err != nil {
				return err
			}

			if admit {
				return admitRepair(command.Context(), request, requestPath, revisionPatch, nonNilNow(dependencies.now)())
			}

			if normalize {
				raw, err := readOptionalWorkerFile(inputPath, operation.MaxEnvelopeBytes)
				if err != nil {
					raw = nil // Missing or unreadable worker output is normalized as worker-error.
				}

				envelope := normalizeRepairEnvelope(raw, request, candidatePath, stepOutcome, nonNilNow(dependencies.now)())

				encoded, err := encodeRepairEnvelope(envelope)
				if err != nil {
					return err
				}

				return writeWorkerFile(outputPath, encoded)
			}

			if agentImage == "" || agentProvider == "" {
				return fmt.Errorf("%w: --agent-image and --agent-provider are required", errRepairConfiguration)
			}

			now := nonNilNow(dependencies.now)

			deadline, err := repairDeadline(deadlineValue, timeBudget, now())
			if err != nil {
				return err
			}

			if validationReserve <= 0 {
				return fmt.Errorf("%w: --validation-reserve must be positive", errRepairConfiguration)
			}

			checkoutDeadline := deadline.Add(-validationReserve)

			setupContext, cancel := context.WithDeadline(command.Context(), checkoutDeadline)
			defer cancel()

			finishSetupTimeout := func() error {
				return writeRepairResult(request, remediation.RepairResult{
					Outcome: operation.OutcomeTimeBudgetExhausted, RepairIteration: request.RepairIteration,
					Reason: "remaining time cannot complete checkout and validation",
				}, outputPath, now())
			}
			if !now().Before(checkoutDeadline) {
				return finishSetupTimeout()
			}

			baseSHA := request.BaseSHA
			if baseSHA == "" {
				baseSHA, err = resolveRepairBase(setupContext, request.Finding.Repository)
				if err != nil {
					if errors.Is(setupContext.Err(), context.DeadlineExceeded) {
						return finishSetupTimeout()
					}

					return err
				}
			}

			workspace := filepath.Join(workspaceRoot, request.OperationID)
			if err := prepareRepairCheckout(setupContext, request.Finding.Repository, baseSHA, workspace); err != nil {
				if errors.Is(setupContext.Err(), context.DeadlineExceeded) {
					return finishSetupTimeout()
				}

				return err
			}

			outputDirectory := filepath.Join(outputRoot, request.OperationID)
			if err := os.MkdirAll(outputDirectory, 0o750); err != nil {
				return fmt.Errorf("create repair output: %w", err)
			}

			profile, err := agent.NewOpenCodeProfile(agent.OpenCodeOptions{
				Image: agentImage, ProviderURL: agentProvider, Network: agentNetwork, ProxyURL: agentProxy,
			})
			if err != nil {
				return err
			}

			validators, err := newParityValidators()
			if err != nil {
				return err
			}

			agentRunner := remediation.AgentRemediator{
				Runner: agent.Podman{}, Profile: profile, WorkspaceRoot: workspaceRoot, OutputRoot: outputRoot,
			}
			loop := remediation.RepairLoop{Agent: agentRunner, Validators: validators, Now: dependencies.now}

			result, err := loop.Run(command.Context(), remediation.RepairRequest{
				OperationID: request.OperationID, Run: request.Run, StartingIteration: request.RepairIteration,
				Finding: request.Finding, Classification: request.Classification, BaseSHA: baseSHA, FailedHeadSHA: request.FailedHeadSHA,
				ContextRef: request.ContextRef, Guidance: request.Guidance, WorkflowPath: request.WorkflowPath,
				WorkspaceRoot: workspaceRoot, OutputRoot: outputRoot,
				InitialPatchPath: revisionPatch,
				Deadline:         deadline, ValidationReserve: validationReserve, CandidatePath: candidatePath, StatsPath: statsPath,
			})
			if err != nil {
				return err
			}

			return writeRepairResult(request, result, outputPath, now())
		},
	}

	command.Flags().StringVar(&requestPath, "request", "repair-request.json", "Versioned repair request")
	command.Flags().StringVar(&workspaceRoot, "workspace-root", "repair-workspace", "Parent for the clean target checkout")
	command.Flags().StringVar(&outputRoot, "output-root", "repair-output", "Private agent and validator output root")
	command.Flags().StringVar(&candidatePath, "candidate", "repair-output/candidate.zip", "Validated candidate bundle output")
	command.Flags().StringVar(&statsPath, "stats", "repair-output/stats.json", "Public per-attempt statistics output")
	command.Flags().StringVar(&outputPath, "output", "repair-output/envelope.json", "Normalized operation envelope output")
	command.Flags().StringVar(&inputPath, "input", "repair-output/envelope-raw.json", "Unnormalized worker envelope")
	command.Flags().StringVar(&agentImage, "agent-image", "", "Digest-pinned OpenCode agent image")
	command.Flags().StringVar(&agentProvider, "agent-provider", "", "Isolated OpenRouter gateway base URL")
	command.Flags().StringVar(&agentNetwork, "agent-network", "snapforge-repair", "Restricted rootless Podman network")
	command.Flags().StringVar(&agentProxy, "agent-proxy", "", "Allowlisting HTTP proxy for the agent network")
	command.Flags().StringVar(&deadlineValue, "deadline", "", "Overall repair deadline in RFC3339; defaults to time-budget")
	command.Flags().DurationVar(&timeBudget, "time-budget", 300*time.Minute, "Go repair budget below the Actions job timeout")
	command.Flags().DurationVar(&validationReserve, "validation-reserve", 45*time.Minute, "Minimum time reserved for another validation")
	command.Flags().StringVar(&stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	command.Flags().BoolVar(&normalize, "normalize", false, "Normalize worker output without agent or provider access")
	command.Flags().BoolVar(&admit, "admit", false, "Verify the published reservation and retrieve the bound revision patch")
	command.Flags().StringVar(&revisionPatch, "revision-patch", "", "Private path for the verified predecessor patch")
	command.MarkFlagsMutuallyExclusive("normalize", "admit")
	requireFlags(command, "request")

	return command
}

func writeRepairResult(request repairCommandRequest, result remediation.RepairResult, outputPath string, occurredAt time.Time) error {
	envelope, err := newRepairEnvelope(request, result, occurredAt)
	if err != nil {
		return err
	}

	encoded, err := encodeRepairEnvelope(envelope)
	if err != nil {
		return err
	}

	return writeWorkerFile(outputPath, encoded)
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
		return time.Time{}, fmt.Errorf("%w: time budget must be positive", errRepairConfiguration)
	}

	return now.Add(budget), nil
}
