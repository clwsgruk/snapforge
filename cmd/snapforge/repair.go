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
	repairAdmit     repairCommandMode = "admit"
	repairRun       repairCommandMode = "run"
	repairNormalize repairCommandMode = "normalize"
)

type repairCommandOptions struct {
	run                                                      repair.WorkerOptions
	workDir, requestPath, inputPath, stepOutcome, vmTemplate string
	githubOutput, operationID, guidance, resultDirectory     string
	setup                                                    agentSetupFlags
}

func newRepairGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := newCommandGroup("repair", "Admit, run, validate and stage repairs")
	group.AddCommand(
		newRepairPhaseCommand(dependencies, repairAdmit, "Admit a published repair reservation"),
		newRepairPhaseCommand(dependencies, repairRun, "Run a bounded repair for an admitted finding"),
		newRepairPhaseCommand(dependencies, repairNormalize, "Normalize the result of a repair run"),
		newRepairValidateCommand(),
		newRepairStageCommand(),
	)

	return group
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
	o.resolvePaths(command, mode)

	if mode == repairAdmit {
		return o.admitClaim(command)
	}

	request, err := repair.ReadWorkerRequest(o.requestPath)
	if err != nil {
		return err
	}

	if mode == repairNormalize {
		return o.normalizeResult(command, request)
	}

	if request.RepairIteration > 0 {
		o.run.RevisionPatch = repairPathDefault(command, "revision-patch", o.run.RevisionPatch, repairPaths(o.workDir).revisionPatch)
	}

	o.run.PublicEvidenceDir = filepath.Join(o.workDir, "result", "public")

	o.run.Log = command.ErrOrStderr()
	if !command.Flags().Changed("agent-image") {
		o.run.AgentImage = os.Getenv("AGENT_IMAGE")
	}

	if o.run.AgentImage == "" {
		return fmt.Errorf("%w: --agent-image or AGENT_IMAGE is required", repair.ErrWorkerConfiguration)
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

func (o repairCommandOptions) normalizeResult(command *cobra.Command, request repair.Request) error {
	outcome, err := o.setup.outcome()
	if err != nil {
		return err
	}

	return repair.WriteResult(request, repair.ResultFiles{
		Directory: o.resultDirectory, RawEnvelope: o.inputPath, Candidate: o.run.CandidatePath,
		GitHubOutput: githubOutputPath(command, o.githubOutput),
		StepOutcome:  operation.StepOutcome(o.stepOutcome), SetupOutcome: outcome,
	}, o.run.Now())
}

func (o *repairCommandOptions) bindFlags(command *cobra.Command, mode repairCommandMode) {
	flags := command.Flags()
	defaults := repairPaths(".")

	flags.StringVar(&o.workDir, "work-dir", ".", "Parent of the repair's private inputs and public artifacts")
	flags.StringVar(&o.requestPath, "request", defaults.request, "Versioned repair request")

	switch mode {
	case repairAdmit:
		flags.StringVar(&o.operationID, "operation-id", "", "Reserved repair operation ID from the caller")
		flags.StringVar(&o.guidance, "guidance", "", "Guidance bound to the accepted revision decision")
		flags.StringVar(&o.run.RevisionPatch, "revision-patch", defaults.revisionPatch, "Private path for the verified predecessor patch")
		requireFlags(command, "operation-id")
	case repairRun:
		o.bindRunFlags(command, defaults)
		flags.StringVar(&o.run.RevisionPatch, "revision-patch", "", "Verified predecessor patch for a revision (defaults to private/revision.patch under --work-dir for revisions)")
		flags.StringVar(&o.run.CandidatePath, "candidate", defaults.candidate, "Validated candidate bundle")
		flags.StringVar(&o.run.OutputPath, "output", defaults.rawEnvelope, "Private worker envelope")
	case repairNormalize:
		o.setup.bind(command)
		flags.StringVar(&o.resultDirectory, "result-dir", defaults.result, "Directory for the bounded direct publication artifact")
		flags.StringVar(&o.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
		flags.StringVar(&o.inputPath, "input", defaults.rawEnvelope, "Unnormalized worker envelope")
		flags.StringVar(&o.stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
		flags.StringVar(&o.run.CandidatePath, "candidate", defaults.candidate, "Validated candidate bundle")
	}
}

func (o *repairCommandOptions) bindRunFlags(command *cobra.Command, defaults repairCommandPaths) {
	flags := command.Flags()
	flags.StringVar(&o.run.WorkspaceRoot, "workspace-root", defaults.workspace, "Parent for the private target checkout")
	flags.StringVar(&o.run.OutputRoot, "output-root", defaults.privateOutput, "Private agent and validator output root")
	flags.StringVar(&o.run.StatsPath, "stats", defaults.stats, "Public per-attempt statistics output")

	flags.StringVar(&o.run.AgentImage, "agent-image", "", "Full local Docker image ID of the source-built OpenCode agent (defaults to AGENT_IMAGE)")

	flags.StringVar(&o.vmTemplate, "validation-vm-template", "", "Stopped trusted LXD VM template for native parity validation")
	flags.StringVar(&o.run.Deadline, "deadline", "", "Overall repair deadline in RFC3339, defaults to time-budget")
	flags.DurationVar(&o.run.TimeBudget, "time-budget", 300*time.Minute, "Go repair budget below the Actions job timeout")
	flags.DurationVar(&o.run.ValidationReserve, "validation-reserve", 45*time.Minute, "Minimum time reserved for another validation")
}

func (o *repairCommandOptions) resolvePaths(command *cobra.Command, mode repairCommandMode) {
	paths := repairPaths(o.workDir)
	o.run.CredentialDirectory = filepath.Dir(paths.request)
	o.requestPath = repairPathDefault(command, "request", o.requestPath, paths.request)
	o.run.WorkspaceRoot = repairPathDefault(command, "workspace-root", o.run.WorkspaceRoot, paths.workspace)
	o.run.OutputRoot = repairPathDefault(command, "output-root", o.run.OutputRoot, paths.privateOutput)
	o.run.CandidatePath = repairPathDefault(command, "candidate", o.run.CandidatePath, paths.candidate)
	o.run.StatsPath = repairPathDefault(command, "stats", o.run.StatsPath, paths.stats)

	o.inputPath = repairPathDefault(command, "input", o.inputPath, paths.rawEnvelope)
	if mode == repairRun {
		o.run.OutputPath = repairPathDefault(command, "output", o.run.OutputPath, paths.rawEnvelope)
	}

	if mode == repairNormalize {
		o.resultDirectory = repairPathDefault(command, "result-dir", o.resultDirectory, paths.result)
	}
}

type repairCommandPaths struct {
	request, workspace, privateOutput, revisionPatch string
	candidate, stats, rawEnvelope, result            string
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
		rawEnvelope:   filepath.Join(privateDir, "envelope-raw.json"),
		result:        filepath.Join(workDir, "result"),
	}
}

func repairPathDefault(command *cobra.Command, name, value, fallback string) string {
	if command.Flags().Changed(name) {
		return value
	}

	return fallback
}

func newRepairValidateCommand() *cobra.Command {
	const repositoryFlag = "target-repository"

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

func newRepairStageCommand() *cobra.Command {
	var options repair.DurableStaging

	command := &cobra.Command{
		Use: "stage", Short: "Stage the exact published validation candidate", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run, err := inlineRepairRun()
			if err != nil {
				return err
			}

			options.Run = run
			options.ReadToken = os.Getenv("GITHUB_TOKEN")
			options.CanWrite = os.Getenv("GH_TOKEN") != ""
			options.GitHubOutput = githubOutputPath(cmd, options.GitHubOutput)

			return repair.StageDurable(cmd.Context(), options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.OperationID, "operation-id", "", "Reserved repair operation")
	flags.StringVar(&options.ValidationID, "validation-event-id", "", "Accepted validation event")
	flags.StringVar(&options.WorkDir, "workspace-root", "", "Private staging work directory")
	flags.StringVar(&options.ResultDir, "result-dir", "", "Directory for the bounded direct publication artifact")
	flags.StringVar(&options.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "operation-id", "validation-event-id", "workspace-root", "result-dir")

	return command
}
