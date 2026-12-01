package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

type repairCommandMode string

const (
	repairLegacy    repairCommandMode = "repair"
	repairAdmit     repairCommandMode = "admit"
	repairRun       repairCommandMode = "run"
	repairNormalize repairCommandMode = "normalize"
)

func newRepairGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := &cobra.Command{Use: "repair", Short: "Admit, run, validate and stage repairs", Args: cobra.NoArgs}
	group.AddCommand(
		newRepairPhaseCommand(dependencies, repairAdmit, "Admit a published repair reservation"),
		newRepairPhaseCommand(dependencies, repairRun, "Run a bounded repair for an admitted finding"),
		newRepairPhaseCommand(dependencies, repairNormalize, "Normalize the result of a repair run"),
		newRepairValidateCommand(),
		newRepairStageCommand(),
	)

	return keepLegacyGroup(group, newRepairCommand(dependencies))
}

func newRepairCommand(dependencies workerDependencies) *cobra.Command {
	return newRepairPhaseCommand(dependencies, repairLegacy, "Run the bounded agent repair loop for a finding")
}

func newRepairPhaseCommand(dependencies workerDependencies, mode repairCommandMode, summary string) *cobra.Command {
	var (
		workDir           string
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
		validatorTemplate string
		deadlineValue     string
		timeBudget        time.Duration
		validationReserve time.Duration
		stepOutcome       string
		revisionPatch     string
		normalize         bool
		admit             bool
	)

	command := &cobra.Command{
		Use:   string(mode),
		Short: summary,
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if mode != repairLegacy {
				paths := repairPaths(workDir)
				requestPath = repairPathDefault(command, "request", requestPath, paths.request)
				workspaceRoot = repairPathDefault(command, "workspace-root", workspaceRoot, paths.workspace)
				outputRoot = repairPathDefault(command, "output-root", outputRoot, paths.privateOutput)
				candidatePath = repairPathDefault(command, "candidate", candidatePath, paths.candidate)
				statsPath = repairPathDefault(command, "stats", statsPath, paths.stats)
				inputPath = repairPathDefault(command, "input", inputPath, paths.rawEnvelope)

				outputDefault := paths.envelope
				if mode == repairRun {
					outputDefault = paths.rawEnvelope
				}

				outputPath = repairPathDefault(command, "output", outputPath, outputDefault)
			}

			data, err := workerprocess.ReadFile(requestPath, operation.MaxEnvelopeBytes)
			if err != nil {
				return fmt.Errorf("read repair request: %w", err)
			}

			request, err := decodeRepairCommandRequest(data)
			if err != nil {
				return err
			}

			if (mode == repairAdmit || mode == repairRun) && request.RepairIteration > 0 {
				revisionPatch = repairPathDefault(command, "revision-patch", revisionPatch, repairPaths(workDir).revisionPatch)
			}

			if mode == repairAdmit || admit {
				return admitRepair(command.Context(), request, requestPath, revisionPatch, nonNilNow(dependencies.now)())
			}

			if mode == repairNormalize || normalize {
				raw, err := workerprocess.ReadOptionalFile(inputPath, operation.MaxEnvelopeBytes)
				if err != nil {
					raw = nil // Missing or unreadable worker output is normalized as worker-error.
				}

				envelope := normalizeRepairEnvelope(raw, request, candidatePath, stepOutcome, nonNilNow(dependencies.now)())

				encoded, err := encodeRepairEnvelope(envelope)
				if err != nil {
					return err
				}

				return workerprocess.WriteFile(outputPath, encoded)
			}

			if mode == repairRun && !command.Flags().Changed("agent-image") {
				agentImage = os.Getenv("AGENT_IMAGE")
			}

			if agentImage == "" || agentProvider == "" {
				if mode == repairRun {
					return fmt.Errorf("%w: --agent-image or AGENT_IMAGE, and --agent-provider are required", errRepairConfiguration)
				}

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
				return writeRepairResult(request, repair.LoopResult{
					Outcome: operation.OutcomeTimeBudgetExhausted, RepairIteration: request.RepairIteration,
					Reason: "remaining time cannot complete checkout and validation",
				}, outputPath, now())
			}
			if !now().Before(checkoutDeadline) {
				return finishSetupTimeout()
			}

			baseSHA := request.BaseSHA
			if baseSHA == "" {
				return repair.ErrInvalidReservation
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

			agentRunner := repair.AgentRemediator{
				Runner: agent.Podman{}, Profile: profile, WorkspaceRoot: workspaceRoot, OutputRoot: outputRoot,
			}
			loop := repair.Loop{Agent: agentRunner, Validators: lxdParityRunner{template: validatorTemplate}, Now: dependencies.now}

			result, err := loop.Run(command.Context(), repair.LoopRequest{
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

	flags := command.Flags()
	if mode == repairLegacy {
		flags.StringVar(&requestPath, "request", "repair-request.json", "Versioned repair request")
	} else {
		flags.StringVar(&requestPath, "request", "private/repair-request.json", "Versioned repair request")
		flags.StringVar(&workDir, "work-dir", ".", "Parent of the repair's private inputs and public artifacts")
	}

	defaults := repairPaths(".")
	if mode == repairLegacy {
		defaults = repairCommandPaths{
			workspace: "repair-workspace", privateOutput: "repair-output", candidate: "repair-output/candidate.zip",
			stats: "repair-output/stats.json", envelope: "repair-output/envelope.json", rawEnvelope: "repair-output/envelope-raw.json",
		}
	}

	if mode == repairLegacy || mode == repairRun {
		flags.StringVar(&workspaceRoot, "workspace-root", defaults.workspace, "Parent for the private target checkout")
		flags.StringVar(&outputRoot, "output-root", defaults.privateOutput, "Private agent and validator output root")
		flags.StringVar(&statsPath, "stats", defaults.stats, "Public per-attempt statistics output")

		imageHelp := "Digest-pinned OpenCode agent image"
		if mode == repairRun {
			imageHelp += " (defaults to AGENT_IMAGE)"
		}

		flags.StringVar(&agentImage, "agent-image", "", imageHelp)
		flags.StringVar(&agentProvider, "agent-provider", "", "Isolated OpenRouter gateway base URL")
		flags.StringVar(&agentNetwork, "agent-network", "snapforge-repair", "Restricted rootless Podman network")
		flags.StringVar(&agentProxy, "agent-proxy", "", "Allowlisting HTTP proxy for the agent network")
		flags.StringVar(&validatorTemplate, "validation-vm-template", "", "Stopped trusted LXD VM template for native parity validation")
		flags.StringVar(&deadlineValue, "deadline", "", "Overall repair deadline in RFC3339, defaults to time-budget")
		flags.DurationVar(&timeBudget, "time-budget", 300*time.Minute, "Go repair budget below the Actions job timeout")
		flags.DurationVar(&validationReserve, "validation-reserve", 45*time.Minute, "Minimum time reserved for another validation")
	}

	if mode == repairLegacy || mode == repairNormalize {
		flags.StringVar(&inputPath, "input", defaults.rawEnvelope, "Unnormalized worker envelope")
		flags.StringVar(&stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	}

	if mode != repairAdmit {
		flags.StringVar(&candidatePath, "candidate", defaults.candidate, "Validated candidate bundle")

		outputDefault := defaults.envelope
		if mode == repairRun {
			outputDefault = defaults.rawEnvelope
		}

		flags.StringVar(&outputPath, "output", outputDefault, "Operation envelope output")
	}

	if mode != repairNormalize {
		flags.StringVar(&revisionPatch, "revision-patch", "", "Private path for the verified predecessor patch")
	}

	if mode == repairLegacy {
		flags.BoolVar(&normalize, "normalize", false, "Normalize worker output without agent or provider access")
		flags.BoolVar(&admit, "admit", false, "Verify the published reservation and retrieve the bound revision patch")
		command.MarkFlagsMutuallyExclusive("normalize", "admit")
		requireFlags(command, "request")
	}

	return command
}

type repairCommandPaths struct {
	request, workspace, privateOutput, revisionPatch string
	candidate, stats, envelope, rawEnvelope          string
}

func repairPaths(workDir string) repairCommandPaths {
	privateDir := filepath.Join(workDir, "private")
	publicDir := filepath.Join(workDir, "public")

	return repairCommandPaths{
		request:       filepath.Join(privateDir, "repair-request.json"),
		workspace:     filepath.Join(privateDir, "workspace"),
		privateOutput: filepath.Join(privateDir, "output"),
		revisionPatch: filepath.Join(privateDir, "revision.patch"),
		candidate:     filepath.Join(publicDir, "candidate.zip"),
		stats:         filepath.Join(publicDir, "stats.json"),
		envelope:      filepath.Join(publicDir, "envelope.json"),
		rawEnvelope:   filepath.Join(privateDir, "envelope-raw.json"),
	}
}

func repairPathDefault(command *cobra.Command, name, value, fallback string) string {
	if command.Flags().Changed(name) {
		return value
	}

	return fallback
}

func writeRepairResult(request repairCommandRequest, result repair.LoopResult, outputPath string, occurredAt time.Time) error {
	envelope, err := newRepairEnvelope(request, result, occurredAt)
	if err != nil {
		return err
	}

	encoded, err := encodeRepairEnvelope(envelope)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(outputPath, encoded)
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
