package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/validation"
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

type repairCommandOptions struct {
	run                                                      repair.WorkerOptions
	workDir, requestPath, inputPath, stepOutcome, vmTemplate string
	githubOutput, operationID, guidance, resultDirectory     string
	admit, normalize                                         bool
	setup                                                    agentSetupFlags
}

func newRepairGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := &cobra.Command{Use: "repair", Short: "Prepare, admit, run, validate and stage repairs", Args: cobra.NoArgs}
	group.AddCommand(
		newRepairPrepareCommand(dependencies),
		newRepairPhaseCommand(dependencies, repairAdmit, "Admit a published repair reservation"),
		newRepairPhaseCommand(dependencies, repairRun, "Run a bounded repair for an admitted finding"),
		newRepairPhaseCommand(dependencies, repairNormalize, "Normalize the result of a repair run"),
		newRepairFinalizeCommand(),
		newRepairValidateCommand(),
		newRepairStageCommand(),
	)

	return keepLegacyGroup(group, newRepairCommand(dependencies))
}

func newRepairCommand(dependencies workerDependencies) *cobra.Command {
	return newRepairPhaseCommand(dependencies, repairLegacy, "Run the bounded agent repair loop for a finding")
}

func newRepairPhaseCommand(dependencies workerDependencies, mode repairCommandMode, summary string) *cobra.Command {
	options := repairCommandOptions{run: repair.WorkerOptions{Now: nonNilNow(dependencies.now)}}
	command := &cobra.Command{
		Use: string(mode), Short: summary, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return options.execute(command, mode)
		},
	}
	options.bindFlags(command, mode)

	return command
}

func (o repairCommandOptions) execute(command *cobra.Command, mode repairCommandMode) error {
	if mode != repairLegacy {
		o.resolvePaths(command, mode)
	}

	if mode == repairAdmit && o.operationID != "" {
		return o.admitClaim(command)
	}

	request, err := repair.ReadWorkerRequest(o.requestPath)
	if err != nil {
		return err
	}

	if (mode == repairAdmit || mode == repairRun) && request.RepairIteration > 0 {
		o.run.RevisionPatch = repairPathDefault(command, "revision-patch", o.run.RevisionPatch, repairPaths(o.workDir).revisionPatch)
	}

	if mode == repairAdmit || o.admit {
		token := os.Getenv("SNAPFORGE_ADMISSION_TOKEN")

		return repair.AdmitWorker(command.Context(), request, o.requestPath, o.run.RevisionPatch, token, o.run.Now())
	}

	if mode == repairNormalize || o.normalize {
		return o.normalizeResult(command, mode, request)
	}

	if mode == repairRun {
		if request.Run.Workflow != "repair.yml" {
			o.run.PublicEvidenceDir = filepath.Join(o.workDir, "result", "public")
		}

		o.run.Log = command.ErrOrStderr()
		if !command.Flags().Changed("agent-image") {
			o.run.Agent.Image = os.Getenv("AGENT_IMAGE")
		}
	}

	if o.run.Agent.Image == "" {
		if mode == repairRun {
			return fmt.Errorf("%w: --agent-image or AGENT_IMAGE is required", repair.ErrWorkerConfiguration)
		}

		return fmt.Errorf("%w: --agent-image is required", repair.ErrWorkerConfiguration)
	}

	o.run.Validators = validation.LXDRunner{Template: o.vmTemplate}

	return repair.RunWorker(command.Context(), request, o.run)
}

func (o repairCommandOptions) admitClaim(command *cobra.Command) error {
	run, err := inlineRepairRun()
	if err != nil {
		return err
	}

	revisionPatch := repairPathDefault(command, "revision-patch", o.run.RevisionPatch, repairPaths(o.workDir).revisionPatch)

	return repair.AdmitClaim(command.Context(), run, o.operationID, o.guidance, o.requestPath, revisionPatch,
		os.Getenv("SNAPFORGE_ADMISSION_TOKEN"), o.run.Now())
}

func inlineRepairRun() (operation.Run, error) {
	repository := os.Getenv("GITHUB_REPOSITORY")
	workflow, ok := strings.CutPrefix(os.Getenv("GITHUB_WORKFLOW_REF"), repository+"/.github/workflows/")

	workflow, supported := strings.CutSuffix(workflow, "@refs/heads/gha")
	if !ok || !supported || (workflow != operation.MonitorWorkflow && workflow != "decision.yml") {
		return operation.Run{}, repair.ErrInvalidReservation
	}

	return workerprocess.ResolveRun(operation.Run{Workflow: workflow}, workerprocess.RunOverrides{})
}

func (o repairCommandOptions) normalizeResult(command *cobra.Command, mode repairCommandMode, request repair.Request) error {
	githubOutput := ""
	if mode == repairNormalize {
		githubOutput = githubOutputPath(command, o.githubOutput)
	}

	outcome, err := o.setup.outcome()
	if err != nil {
		return err
	}

	if o.resultDirectory != "" {
		return repair.WriteResult(request, repair.ResultFiles{
			Directory: o.resultDirectory, RawEnvelope: o.inputPath, Candidate: o.run.CandidatePath, GitHubOutput: githubOutput,
			StepOutcome: operation.StepOutcome(o.stepOutcome), SetupOutcome: outcome,
		}, o.run.Now())
	}

	return repair.NormalizeWorker(request, o.inputPath, o.run.CandidatePath, o.run.OutputPath, githubOutput,
		operation.StepOutcome(o.stepOutcome), outcome, o.run.Now())
}

func (o *repairCommandOptions) bindFlags(command *cobra.Command, mode repairCommandMode) {
	flags := command.Flags()
	defaults := repairPaths(".")
	requestDefault := "private/repair-request.json"

	if mode == repairLegacy {
		requestDefault = "repair-request.json"
		defaults = repairCommandPaths{
			workspace: "repair-workspace", privateOutput: "repair-output", candidate: "repair-output/candidate.zip",
			stats: "repair-output/stats.json", envelope: "repair-output/envelope.json", rawEnvelope: "repair-output/envelope-raw.json",
		}
	} else {
		flags.StringVar(&o.workDir, "work-dir", ".", "Parent of the repair's private inputs and public artifacts")
	}

	flags.StringVar(&o.requestPath, "request", requestDefault, "Versioned repair request")

	if mode == repairAdmit {
		flags.StringVar(&o.operationID, "operation-id", "", "Reserved repair operation ID from the caller")
		flags.StringVar(&o.guidance, "guidance", "", "Guidance bound to the accepted revision decision")
	}

	if mode == repairLegacy || mode == repairRun {
		o.bindRunFlags(command, mode, defaults)
	}

	if mode == repairNormalize {
		o.setup.bind(command)
		flags.StringVar(&o.resultDirectory, "result-dir", "", "Directory for the bounded direct publication artifact")
		flags.StringVar(&o.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

	if mode == repairLegacy || mode == repairNormalize {
		flags.StringVar(&o.inputPath, "input", defaults.rawEnvelope, "Unnormalized worker envelope")
		flags.StringVar(&o.stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	}

	if mode != repairAdmit {
		flags.StringVar(&o.run.CandidatePath, "candidate", defaults.candidate, "Validated candidate bundle")
		flags.StringVar(&o.run.OutputPath, "output", defaults.output(mode), "Operation envelope output")
	}

	if mode != repairNormalize {
		flags.StringVar(&o.run.RevisionPatch, "revision-patch", "", "Private path for the verified predecessor patch")
	}

	if mode == repairLegacy {
		flags.BoolVar(&o.normalize, "normalize", false, "Normalize worker output without agent or provider access")
		flags.BoolVar(&o.admit, "admit", false, "Verify the published reservation and retrieve the bound revision patch")
		command.MarkFlagsMutuallyExclusive("normalize", "admit")
		requireFlags(command, "request")
	}
}

func (o *repairCommandOptions) bindRunFlags(command *cobra.Command, mode repairCommandMode, defaults repairCommandPaths) {
	flags := command.Flags()
	flags.StringVar(&o.run.WorkspaceRoot, "workspace-root", defaults.workspace, "Parent for the private target checkout")
	flags.StringVar(&o.run.OutputRoot, "output-root", defaults.privateOutput, "Private agent and validator output root")
	flags.StringVar(&o.run.StatsPath, "stats", defaults.stats, "Public per-attempt statistics output")

	imageHelp := "Digest-pinned OpenCode agent image"
	if mode == repairRun {
		imageHelp += " (defaults to AGENT_IMAGE)"
	}

	flags.StringVar(&o.run.Agent.Image, "agent-image", "", imageHelp)

	if mode == repairLegacy {
		flags.StringVar(&o.run.Agent.CredentialDirectory, "agent-credential-dir", "", "Private job directory containing the OpenRouter key")
	}

	flags.StringVar(&o.vmTemplate, "validation-vm-template", "", "Stopped trusted LXD VM template for native parity validation")
	flags.StringVar(&o.run.Deadline, "deadline", "", "Overall repair deadline in RFC3339, defaults to time-budget")
	flags.DurationVar(&o.run.TimeBudget, "time-budget", 300*time.Minute, "Go repair budget below the Actions job timeout")
	flags.DurationVar(&o.run.ValidationReserve, "validation-reserve", 45*time.Minute, "Minimum time reserved for another validation")
}

func (o *repairCommandOptions) resolvePaths(command *cobra.Command, mode repairCommandMode) {
	paths := repairPaths(o.workDir)
	o.run.Agent.CredentialDirectory = filepath.Dir(paths.request)
	o.requestPath = repairPathDefault(command, "request", o.requestPath, paths.request)
	o.run.WorkspaceRoot = repairPathDefault(command, "workspace-root", o.run.WorkspaceRoot, paths.workspace)
	o.run.OutputRoot = repairPathDefault(command, "output-root", o.run.OutputRoot, paths.privateOutput)
	o.run.CandidatePath = repairPathDefault(command, "candidate", o.run.CandidatePath, paths.candidate)
	o.run.StatsPath = repairPathDefault(command, "stats", o.run.StatsPath, paths.stats)
	o.inputPath = repairPathDefault(command, "input", o.inputPath, paths.rawEnvelope)
	o.run.OutputPath = repairPathDefault(command, "output", o.run.OutputPath, paths.output(mode))
}

type repairCommandPaths struct {
	request, workspace, privateOutput, revisionPatch    string
	candidate, stats, envelope, rawEnvelope, normalized string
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
		normalized:    filepath.Join(privateDir, "envelope-normalized.json"),
	}
}

func (p repairCommandPaths) output(mode repairCommandMode) string {
	if mode == repairRun {
		return p.rawEnvelope
	}

	return p.envelope
}

func repairPathDefault(command *cobra.Command, name, value, fallback string) string {
	if command.Flags().Changed(name) {
		return value
	}

	return fallback
}

func newRepairPrepareCommand(dependencies workerDependencies) *cobra.Command {
	options := repair.Preparation{}
	actions := &actionsContext{values: operation.Run{Workflow: "repair.yml"}}

	var workDir string

	command := &cobra.Command{
		Use:   "prepare",
		Short: "Write the private repair request and set its deadline",
		Long: `Write the private repair request and set its deadline.

Provide --operation-id, --target-repository and --finding-id. Run coordinates
default to the Actions environment. For a setup-inclusive budget, supply
--started-at from the first job step.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run, err := actions.run(cmd)
			if err != nil {
				return err
			}

			options.Request.Run = run
			options.OutputPath = repairPathDefault(cmd, "output", options.OutputPath, repairPaths(workDir).request)
			options.GitHubOutput = githubOutputPath(cmd, options.GitHubOutput)

			return options.Write(nonNilNow(dependencies.now)())
		},
	}
	flags := command.Flags()
	flags.StringVar(&actions.values.Repository, "run-repository", "", "Controller repository (defaults to GITHUB_REPOSITORY)")
	flags.Int64Var(&actions.values.ID, "run-id", 0, "Workflow run ID (defaults to GITHUB_RUN_ID)")
	flags.IntVar(&actions.values.Attempt, "run-attempt", 0, "Workflow run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	flags.StringVar(&options.Request.OperationID, "operation-id", "", "Reserved repair operation ID")
	flags.StringVar(&options.Request.Finding.ID, "finding-id", "", "Reserved finding ID")
	flags.StringVar(&options.Request.Finding.Repository, "target-repository", "", "Target owner/name")
	flags.StringVar(&options.Request.Finding.Summary, "finding-summary", "", "Redacted finding summary")
	flags.StringVar(&options.Request.Classification.Summary, "classification-summary", "", "Redacted classification summary")
	flags.StringVar(&options.EvidenceJSON, "classification-evidence-json", "[]", "JSON array of redacted evidence lines")
	flags.StringVar(&options.UsedIterations, "iteration", "0", "Repair iterations already used (0, 1 or 2)")
	flags.StringVar(&options.Request.Lineage.ParentOperationID, "parent-operation-id", "-", "Parent repair operation ID or -")
	flags.StringVar(&options.Request.Lineage.RetryOf, "retry-of", "-", "Previous repair operation ID or -")
	flags.StringVar(&options.Request.RequestID, "request-id", "-", "Operator request ID or -")
	flags.StringVar(&options.Request.ContextRef, "context-ref", "", "Redacted observation reference")
	flags.StringVar(&options.Request.Guidance, "guidance", "", "Redacted operator guidance")
	flags.StringVar(&options.StartedAt, "started-at", "", "RFC3339 job start time (defaults to now)")
	flags.StringVar(&options.TimeBudget, "time-budget-minutes", "300", "Setup-inclusive repair budget in minutes")
	flags.StringVar(&options.ValidationReserve, "validation-reserve-minutes", "45", "Minutes reserved for validation")
	flags.StringVar(&workDir, "work-dir", ".", "Parent of the repair's private inputs and public artifacts")
	flags.StringVar(&options.OutputPath, "output", "private/repair-request.json", "Private repair request file")
	flags.StringVar(&options.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "operation-id", "finding-id", "target-repository")

	return command
}

func newRepairFinalizeCommand() *cobra.Command {
	options := repair.Finalization{}

	var workDir, requestPath, candidateOutcome, statsOutcome string

	command := &cobra.Command{
		Use:   "finalize",
		Short: "Bind uploaded repair evidence and write the publishable envelope",
		Long: `Bind uploaded repair evidence and write the publishable envelope.

Direct repair normalize to private/envelope-normalized.json inside --work-dir,
or pass that phase's output as --input. Supply successful upload outcomes and
IDs for artifacts named by the normalized envelope. Required upload failures
write a retryable worker-error envelope.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths := repairPaths(workDir)
			options.InputPath = repairPathDefault(cmd, "input", options.InputPath, paths.normalized)
			options.OutputPath = repairPathDefault(cmd, "output", options.OutputPath, paths.envelope)
			options.CandidatePath = repairPathDefault(cmd, "candidate", options.CandidatePath, paths.candidate)
			options.StatsPath = repairPathDefault(cmd, "stats", options.StatsPath, paths.stats)
			options.GitHubOutput = githubOutputPath(cmd, options.GitHubOutput)
			options.Candidate.Outcome = operation.StepOutcome(candidateOutcome)
			options.Stats.Outcome = operation.StepOutcome(statsOutcome)

			request, err := repair.ReadWorkerRequest(repairPathDefault(cmd, "request", requestPath, paths.request))
			if err != nil {
				return err
			}

			return options.Write(request)
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", ".", "Parent of the repair's private inputs and public artifacts")
	flags.StringVar(&requestPath, "request", "private/repair-request.json", "Versioned repair request")
	flags.StringVar(&options.InputPath, "input", "private/envelope-normalized.json", "Normalized repair envelope")
	flags.StringVar(&options.OutputPath, "output", "public/envelope.json", "Final operation envelope")
	flags.StringVar(&options.CandidatePath, "candidate", "public/candidate.zip", "Validated candidate bundle")
	flags.StringVar(&options.StatsPath, "stats", "public/stats.json", "Redacted attempt statistics")
	flags.StringVar(&candidateOutcome, "candidate-upload-outcome", "", "Actions candidate upload step outcome")
	flags.StringVar(&options.Candidate.ID, "candidate-artifact-id", "", "Actions candidate artifact ID")
	flags.StringVar(&statsOutcome, "stats-upload-outcome", "", "Actions statistics upload step outcome")
	flags.StringVar(&options.Stats.ID, "stats-artifact-id", "", "Actions statistics artifact ID")
	flags.StringVar(&options.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")

	return command
}

func newValidateCommand() *cobra.Command {
	return newCandidateValidationCommand("repository")
}

func newRepairValidateCommand() *cobra.Command {
	return newCandidateValidationCommand("target-repository")
}

func newCandidateValidationCommand(repositoryFlag string) *cobra.Command {
	input := validation.Input{
		ExecutionID: "validate", Architecture: "amd64", RequiredValidators: operation.RequiredRepairValidators(),
	}

	var (
		outputPath, vmTemplate string
		privateLogs            bool
	)

	command := &cobra.Command{
		Use: "validate", Short: "Run parity validators on an exact repair candidate", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			runner, err := parityRunner(vmTemplate)
			if err != nil {
				return err
			}

			return validation.WriteParityReport(command.Context(), runner, input, outputPath, vmTemplate != "", privateLogs)
		},
	}
	flags := command.Flags()
	flags.StringVar(&input.Workspace, "workspace", "", "Exact candidate checkout")
	flags.StringVar(&input.Repository, repositoryFlag, "", "Target owner/name")
	flags.StringVar(&input.BaseSHA, "base-sha", "", "Candidate base commit")
	flags.StringVar(&input.OutputDir, "output-dir", "validation-output", "Private validator logs and temporary snap")
	flags.StringVar(&outputPath, "output", "validation-report.json", "Public redacted validation report")
	flags.StringVar(&input.WorkflowPath, "workflow", "", "Original failed workflow path to retain")
	flags.BoolVar(&privateLogs, "private-guest-evidence", false, "Include private command evidence paths for the validation VM transport")
	flags.StringVar(&vmTemplate, "validation-vm-template", "", "Stopped trusted LXD VM template for isolated validation")
	flags.StringVar(&input.TreeSHA, "tree-sha", "", "Expected candidate Git tree for guest validation")
	flags.StringVar(&input.PatchDigest, "patch-digest", "", "Expected complete candidate patch digest")
	flags.StringVar(&input.PatchPath, "patch", "", "Complete candidate patch used in the isolated guest")
	command.MarkFlagsMutuallyExclusive("private-guest-evidence", "validation-vm-template")
	requireFlags(command, "workspace", repositoryFlag, "base-sha")

	return command
}

func parityRunner(template string) (validation.ReportRunner, error) {
	if template == "" {
		return validation.NewParity()
	}

	return validation.LXDRunner{Template: template}, nil
}

func newStageRepairCommand() *cobra.Command {
	return newCandidateStagingCommand("stage-repair", "repository", false)
}

func newRepairStageCommand() *cobra.Command {
	command := newCandidateStagingCommand("stage", "run-repository", true)
	command.Long = `Stage an exactly bound, published repair candidate.

Provide --operation-id, --validation-event-id, --workspace-root and --result-dir
to read the committed candidate in the owning Actions run. For retained legacy
events, provide --validation-envelope, --candidate and --output. Legacy run
coordinates default to GITHUB_REPOSITORY, GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT.`

	return command
}

func newCandidateStagingCommand(name, repositoryFlag string, useActionsContext bool) *cobra.Command {
	options := repair.StagingOptions{Run: operation.Run{Workflow: "repair.yml"}}

	var operationID, resultDir string

	command := &cobra.Command{
		Use: name, Short: "Stage an exactly bound, published repair candidate", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if operationID != "" {
				return executeDurableRepairStage(cmd, options, operationID, resultDir)
			}

			return executeRepairStage(cmd, options, repositoryFlag, useActionsContext)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.ValidationFile, "validation-envelope", "", "Validated worker envelope from this Actions run")
	flags.StringVar(&options.ValidationID, "validation-event-id", "", "Published validation event identifier")
	flags.StringVar(&options.Archive, "candidate", "", "Verified repair ZIP from this Actions run")
	flags.StringVar(&options.WorkspaceRoot, "workspace-root", "", "Private staging work directory")
	flags.StringVar(&options.OutputPath, "output", "", "Staging envelope output")
	flags.StringVar(&options.Run.Repository, repositoryFlag, "", "Controller repository")
	flags.Int64Var(&options.Run.ID, "run-id", 0, "Executing workflow run ID")
	flags.IntVar(&options.Run.Attempt, "run-attempt", 0, "Executing workflow run attempt")

	if useActionsContext {
		flags.StringVar(&operationID, "operation-id", "", "Reserved repair operation")
		flags.StringVar(&resultDir, "result-dir", "", "Directory for the bounded direct publication artifact")
		command.MarkFlagsRequiredTogether("operation-id", "result-dir")
		flags.StringVar(&options.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

	return command
}

func executeDurableRepairStage(cmd *cobra.Command, options repair.StagingOptions, operationID, resultDir string) error {
	run, err := inlineRepairRun()
	if err != nil {
		return err
	}

	return repair.StageDurable(cmd.Context(), repair.DurableStaging{
		Run: run, OperationID: operationID, ValidationID: options.ValidationID, WorkDir: options.WorkspaceRoot, ResultDir: resultDir,
		ReadToken: os.Getenv("GITHUB_TOKEN"), CanWrite: os.Getenv("GH_TOKEN") != "",
		GitHubOutput: githubOutputPath(cmd, options.GitHubOutput),
	})
}

func executeRepairStage(cmd *cobra.Command, options repair.StagingOptions, repositoryFlag string, useActionsContext bool) error {
	if useActionsContext {
		run, err := workerprocess.ResolveRun(options.Run, workerprocess.RunOverrides{
			Repository: cmd.Flags().Changed(repositoryFlag),
			ID:         cmd.Flags().Changed("run-id"),
			Attempt:    cmd.Flags().Changed("run-attempt"),
		})
		if err != nil {
			return err
		}

		options.Run = run
		options.GitHubOutput = githubOutputPath(cmd, options.GitHubOutput)
	}

	options.ReadToken = os.Getenv("GITHUB_TOKEN")
	options.CanWrite = os.Getenv("GH_TOKEN") != ""

	return repair.StageWorker(cmd.Context(), options)
}
