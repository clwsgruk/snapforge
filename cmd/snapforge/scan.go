package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newScanCommand(dependencies workerDependencies) *cobra.Command {
	return newScanModeCommand(dependencies, "scan")
}

func newScanGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := &cobra.Command{
		Use:   "scan",
		Short: "Pin inventory and collect repository observations",
	}
	group.AddCommand(newScanPinCommand(dependencies), newScanObserveCommand(dependencies),
		newDiscoverCommand(dependencies), newScanModeCommand(dependencies, "collect"),
		newScanModeCommand(dependencies, "normalize"), newCoverageCommand(dependencies, false))

	return keepLegacyGroup(group, newScanCommand(dependencies))
}

var (
	errSourceManifestAttempt = errors.New("--manifest-input requires an explicit positive --run-attempt")
	errPriorDiscoveryDir     = errors.New("--prior-discovery-dir must identify the Actions download directory")
	errScanRunMismatch       = errors.New("scan ID does not match the Actions run")
)

type discoveryFlags struct {
	job                  scan.DiscoveryJob
	prior                scan.PriorDiscovery
	priorDownloadOutcome string
	workDir              string
	quiet                bool
}

func newDiscoverCommand(dependencies workerDependencies) *cobra.Command {
	var options discoveryFlags

	command := &cobra.Command{
		Use:   "discover",
		Short: "Fetch Tokenator once and emit an immutable manifest and batch matrix",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return options.run(command, dependencies)
		},
	}
	options.bind(command)

	return command
}

func (f *discoveryFlags) bind(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&f.job.Request.ScanID, "scan-id", "", "Stable scan identity (defaults to scan-GITHUB_RUN_ID)")
	flags.StringVar(&f.job.ManifestInput, "manifest-input", "", "Original manifest to reuse on a workflow retry (omit or leave empty for fresh discovery)")
	flags.StringVar(&f.job.ManifestOutput, "manifest-output", "manifest.json", "Manifest artifact path")
	flags.StringVar(&f.job.FailureOutput, "failure-output", "discovery-failure.json", "Inventory failure artifact path")
	flags.StringVar(&f.job.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	flags.StringVar(&f.job.Request.TokenatorRepository, "tokenator-repository", scan.DefaultTokenatorRepository, "Tokenator source repository")
	flags.StringVar(&f.job.Request.TokenatorPath, "tokenator-path", scan.DefaultTokenatorPath, "Tokenator file on the default branch")
	flags.IntVar(&f.job.Request.BatchSize, "batch-size", scan.DefaultBatchSize, "Repositories per scan job")
	flags.IntVar(&f.job.RunAttempt, "run-attempt", 1, "Required source attempt when reusing a manifest. Fresh discovery defaults to GITHUB_RUN_ATTEMPT when set")
	flags.StringVar(&f.prior.Directory, "prior-discovery-dir", "", "Directory containing earlier Actions discovery artifact downloads")
	flags.StringVar(&f.priorDownloadOutcome, "prior-download-outcome", "", "Outcome of the earlier discovery artifact download step")
	flags.StringVar(&f.workDir, "work-dir", "", "Job directory for default discovery artifact paths")
	flags.BoolVar(&f.quiet, "quiet", false, "Suppress the GitHub request count")

	command.MarkFlagsMutuallyExclusive("prior-discovery-dir", "manifest-input")
	command.MarkFlagsMutuallyExclusive("prior-discovery-dir", "run-attempt")
	command.MarkFlagsRequiredTogether("prior-discovery-dir", "prior-download-outcome")
}

func (f discoveryFlags) run(command *cobra.Command, dependencies workerDependencies) error {
	flags := command.Flags()
	if !flags.Changed("scan-id") {
		id, err := workerprocess.RunID(0, false)
		if err != nil {
			return err
		}

		f.job.Request.ScanID = fmt.Sprintf("scan-%d", id)
	}

	attempt, err := discoveryAttempt(f.job.ManifestInput, f.job.RunAttempt, flags.Changed("run-attempt"))
	if err != nil {
		return err
	}

	f.job.RunAttempt = attempt
	f.job.ManifestOutput = scanWorkPath(command, f.workDir, "manifest-output", f.job.ManifestOutput, "discovery/manifest.json")
	f.job.FailureOutput = scanWorkPath(command, f.workDir, "failure-output", f.job.FailureOutput, "discovery/discovery-failure.json")
	f.job.GitHubOutput = githubOutputPath(command, f.job.GitHubOutput)

	var usage scan.RequestUsage
	if !f.quiet {
		defer usage.Report(command.ErrOrStderr())
	}

	dependencies = dependencies.withTransport(&usage)
	if flags.Changed("prior-discovery-dir") {
		if err := f.selectPrior(command, dependencies); err != nil {
			return err
		}
	}

	open := func() (scan.InventoryReader, error) {
		return dependencies.client()
	}

	return f.job.Run(command.Context(), open, nonNilNow(dependencies.now))
}

func (f *discoveryFlags) selectPrior(command *cobra.Command, dependencies workerDependencies) error {
	if f.prior.Directory == "" {
		return errPriorDiscoveryDir
	}

	run, err := workerprocess.ResolveRun(operation.Run{Workflow: "monitor.yml"}, workerprocess.RunOverrides{})
	if err != nil {
		return err
	}

	if f.job.Request.ScanID != fmt.Sprintf("scan-%d", run.ID) {
		return errScanRunMismatch
	}

	f.prior.Run = run
	f.prior.DownloadOutcome = operation.StepOutcome(f.priorDownloadOutcome)
	f.job.ManifestInput, f.job.RunAttempt, err = f.prior.Select(command.Context(), func() (scan.ArtifactLookup, error) {
		return dependencies.client()
	})

	return err
}

func discoveryAttempt(manifestInput string, attempt int, explicit bool) (int, error) {
	if manifestInput != "" && (!explicit || attempt < 1) {
		return 0, errSourceManifestAttempt
	}

	return workerprocess.RunAttempt(attempt, explicit)
}

type scanBatchFlags struct {
	manifestPath string
	batchID      string
	outputPath   string
	inputPath    string
	detailInput  string
	detailOutput string
	stepOutcome  string
	requestID    string
	workDir      string
	githubOutput string
	options      scan.Options
	actions      *actionsContext
	legacy       bool
	normalize    bool
	quiet        bool
}

func newScanModeCommand(dependencies workerDependencies, name string) *cobra.Command {
	flags := scanBatchFlags{legacy: name == "scan", normalize: name == "normalize"}

	summary := "Collect observations for one inventory batch"
	if flags.normalize {
		summary = "Normalize one batch result against its manifest and run identity"
	}

	command := &cobra.Command{
		Use:   name,
		Short: summary,
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return flags.run(command, dependencies)
		},
	}
	flags.bind(command)

	return command
}

func (f *scanBatchFlags) bind(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&f.manifestPath, "manifest", "manifest.json", "Original immutable manifest artifact")
	flags.StringVar(&f.batchID, "batch-id", "", "Manifest batch identity")
	flags.StringVar(&f.requestID, "request-id", "", "Stable dashboard scan request identity")

	f.actions = bindRunFlags(command, "monitor.yml", "", 1)
	requireFlags(command, "batch-id")

	if f.legacy {
		flags.BoolVar(&f.normalize, "normalize", false, "Normalize worker output without GitHub access")
	} else {
		flags.StringVar(&f.workDir, "work-dir", "", "Job directory for default artifact paths")
	}

	outputDefault, detailDefault := "envelope.json", "batch-detail.json"
	if command.Name() == "collect" {
		outputDefault, detailDefault = "envelope-raw.json", "batch-detail-raw.json"
	}

	flags.StringVar(&f.outputPath, "output", outputDefault, "Per-batch envelope path")
	flags.StringVar(&f.detailOutput, "detail-output", detailDefault, "Digest-bound redacted detail path")

	if f.legacy || f.normalize {
		flags.StringVar(&f.inputPath, "input", "envelope-raw.json", "Unnormalized worker envelope path")
		flags.StringVar(&f.detailInput, "detail-input", "batch-detail-raw.json", "Unnormalized redacted detail path")
		flags.StringVar(&f.stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	}

	if !f.legacy && f.normalize {
		flags.StringVar(&f.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

	if f.legacy || !f.normalize {
		flags.BoolVar(&f.quiet, "quiet", false, "Suppress the GitHub request count")
		flags.IntVar(&f.options.FailedLogLines, "failed-log-lines", 80, "Initial failed-job log excerpt line budget")
		flags.IntVar(&f.options.FailedAnnotationLimit, "failed-annotation-limit", 20, "Failed-job annotation budget")
		flags.IntVar(&f.options.RunsPerRepository, "runs-per-repository", 20, "Overall workflow runs per repository")
		flags.IntVar(&f.options.WorkflowRunsPerWorkflow, "workflow-runs-per-workflow", 10, "Runs fetched per known workflow")
	}
}

func (f *scanBatchFlags) run(command *cobra.Command, dependencies workerDependencies) error {
	run, err := f.actions.run(command)
	if err != nil {
		return err
	}

	manifestPath := scanWorkPath(command, f.workDir, "manifest", f.manifestPath, "discovery/manifest.json")

	manifest, err := scan.ReadManifest(manifestPath)
	if err != nil {
		return err
	}

	job := scan.BatchJob{Manifest: manifest, BatchID: f.batchID, Run: run, RequestID: f.requestID}
	if f.normalize {
		return f.normalizeBatch(command, job, nonNilNow(dependencies.now))
	}

	job.Output = scanWorkPath(command, f.workDir, "output", f.outputPath, "envelope-raw.json")
	job.DetailOutput = scanWorkPath(command, f.workDir, "detail-output", f.detailOutput, "batch-detail-raw.json")

	var usage scan.RequestUsage
	if !f.quiet {
		defer usage.Report(command.ErrOrStderr())
	}

	client, err := dependencies.withTransport(&usage).client()
	if err != nil {
		return err
	}

	return job.Collect(command.Context(), client, f.options, nonNilNow(dependencies.now),
		repairAgentDigest.MatchString(os.Getenv("SNAPFORGE_REPAIR_AGENT_DIGEST")))
}

func (f *scanBatchFlags) normalizeBatch(command *cobra.Command, job scan.BatchJob, now func() time.Time) error {
	job.Output = scanWorkPath(command, f.workDir, "output", f.outputPath, "envelope.json")
	job.DetailOutput = scanWorkPath(command, f.workDir, "detail-output", f.detailOutput, "batch-detail.json")

	inputs := scan.BatchNormalization{
		Input:       scanWorkPath(command, f.workDir, "input", f.inputPath, "envelope-raw.json"),
		DetailInput: scanWorkPath(command, f.workDir, "detail-input", f.detailInput, "batch-detail-raw.json"),
		StepOutcome: operation.StepOutcome(f.stepOutcome),
	}
	if !f.legacy {
		inputs.GitHubOutput = githubOutputPath(command, f.githubOutput)
	}

	return job.Normalize(inputs, now)
}

func newReconcileCommand(dependencies workerDependencies) *cobra.Command {
	return newCoverageCommand(dependencies, true)
}

func newCoverageCommand(dependencies workerDependencies, legacy bool) *cobra.Command {
	var (
		manifestPath    string
		failurePath     string
		resultsPath     string
		scanID          string
		inventorySource string
		coverageOutput  string
		envelopeOutput  string
		requestID       string
		workDir         string
		githubOutput    string
		actions         *actionsContext
	)

	resultsFlag, envelopeFlag := "results-dir", "output"
	if legacy {
		resultsFlag, envelopeFlag = "results", "envelope-output"
	}

	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Compare batch results with the manifest and record coverage",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			scanID := scanID
			if !command.Flags().Changed("scan-id") {
				scanID = fmt.Sprintf("scan-%d", run.ID)
			}

			job := scan.CoverageJob{
				ScanID: scanID, InventorySource: inventorySource, Run: run, RequestID: requestID,
				Manifest:       scanWorkPath(command, workDir, "manifest", manifestPath, "discovery/manifest.json"),
				Failure:        scanWorkPath(command, workDir, "discovery-failure", failurePath, "discovery/discovery-failure.json"),
				Results:        scanWorkPath(command, workDir, resultsFlag, resultsPath, "results"),
				EnvelopeOutput: scanWorkPath(command, workDir, envelopeFlag, envelopeOutput, "reconcile/envelope.json"),
				CoverageOutput: scanWorkPath(command, workDir, "coverage-output", coverageOutput, "reconcile/coverage.json"),
			}
			if !legacy {
				job.GitHubOutput = githubOutputPath(command, githubOutput)
			}

			return job.Reconcile(nonNilNow(dependencies.now))
		},
	}

	command.Flags().StringVar(&manifestPath, "manifest", "manifest.json", "Original manifest, if discovery succeeded")
	command.Flags().StringVar(&failurePath, "discovery-failure", "discovery-failure.json", "Discovery failure artifact")
	command.Flags().StringVar(&resultsPath, resultsFlag, "results", "Directory tree of normalized batch results")
	command.Flags().StringVar(&scanID, "scan-id", "", "Stable scan identity (defaults to scan-<run-id>)")
	command.Flags().StringVar(&inventorySource, "inventory-source", scan.DefaultInventorySource, "Default-branch Tokenator URL")
	command.Flags().StringVar(&coverageOutput, "coverage-output", "coverage.json", "Small scan coverage output")
	command.Flags().StringVar(&envelopeOutput, envelopeFlag, "envelope.json", "Terminal scan coverage envelope")
	command.Flags().StringVar(&requestID, "request-id", "", "Stable dashboard scan request identity")
	actions = bindRunFlags(command, "monitor.yml", "", 1)

	if !legacy {
		command.Flags().StringVar(&workDir, "work-dir", "", "Job directory for default artifact paths")
		command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

	return command
}

func scanWorkPath(command *cobra.Command, workDir, flag, explicitPath, relativePath string) string {
	if workDir == "" || command.Flags().Changed(flag) {
		return explicitPath
	}

	return filepath.Join(workDir, filepath.FromSlash(relativePath))
}

func newScanPinCommand(dependencies workerDependencies) *cobra.Command {
	var (
		request        scan.DiscoverRequest
		actions        *actionsContext
		workDir, input string
	)

	command := &cobra.Command{
		Use:   "pin",
		Short: "Write the immutable Tokenator inventory for this monitor run",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			request.ScanID = operation.ScanIDForRun(run.ID)

			usage := scan.RequestUsage{ResponseBytes: 8 << 20}
			defer usage.Report(command.ErrOrStderr())

			open := func() (scan.InventoryReader, error) {
				return dependencies.withTransport(&usage).client()
			}

			return scan.PinInventory(command.Context(), request, run.Attempt, input,
				filepath.Join(workDir, "discovery", "inventory.json"), open, nonNilNow(dependencies.now))
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", "", "Job directory for the discovery artifact")
	flags.StringVar(&input, "inventory-input", "", "Original immutable inventory artifact for a monitor rerun")
	flags.StringVar(&request.TokenatorRepository, "tokenator-repository", scan.DefaultTokenatorRepository, "Tokenator source repository")
	flags.StringVar(&request.TokenatorPath, "tokenator-path", scan.DefaultTokenatorPath, "Tokenator file on the default branch")

	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	requireFlags(command, "work-dir")

	return command
}

func newScanObserveCommand(dependencies workerDependencies) *cobra.Command {
	var (
		job                 scan.ObserveJob
		actions             *actionsContext
		workDir, pinOutcome string
	)

	command := &cobra.Command{
		Use:   "observe",
		Short: "Collect and classify the pinned inventory in one scan result",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			job.Run = run
			job.PinOutcome = operation.StepOutcome(pinOutcome)
			job.Inventory = filepath.Join(workDir, "discovery", "inventory.json")
			job.OutputDir = filepath.Join(workDir, "scan")
			job.GitHubOutput = githubOutputPath(command, job.GitHubOutput)

			usage := scan.RequestUsage{ResponseBytes: 8 << 20}
			defer usage.Report(command.ErrOrStderr())

			open := func() (scan.Gateway, error) {
				return dependencies.withTransport(&usage).client()
			}

			return job.RunJob(command.Context(), open, nonNilNow(dependencies.now))
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", "", "Job directory for discovery and scan artifacts")
	flags.StringVar(&pinOutcome, "pin-outcome", "", "Outcome of the immutable inventory upload or restore step")
	flags.StringVar(&job.RequestID, "request-id", "", "Stable dashboard scan request identity")
	flags.StringVar(&job.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")

	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	requireFlags(command, "work-dir", "pin-outcome")

	return command
}
