package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var (
	defaultGitAPIFactory gitAPIFactory = ledger.NewGitAPI
	errPublisherToken                  = errors.New("SNAPFORGE_PUBLISHER_TOKEN from the publisher App is required")
)

type gitAPIFactory func(ledger.GitAPIOptions) (*ledger.GitAPI, error)

func newStateCommand(dependencies workerDependencies, factory gitAPIFactory) *cobra.Command {
	command := newCommandGroup("state", "Publish or measure data-branch state")
	command.AddCommand(
		newStateBootstrapCommand(factory), newMeasureCommand(dependencies),
		newPublishResultCommand(factory), newPlanMonitorCommand(factory), newFinishMonitorCommand(factory), newStateRecoverCommand(factory),
	)

	command.AddCommand(newMonitorReportCommand(dependencies))

	return command
}

func newStateBootstrapCommand(factory gitAPIFactory) *cobra.Command {
	var repository, apiURL, version string

	command := &cobra.Command{
		Use:   "bootstrap",
		Short: "Create the initial data branch",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			token := os.Getenv("SNAPFORGE_PUBLISHER_TOKEN")
			if token == "" {
				return errPublisherToken
			}

			api, err := factory(ledger.GitAPIOptions{Repository: repository, Token: token, BaseURL: apiURL})
			if err != nil {
				return err
			}

			publisher := ledger.Publisher{API: api, Options: ledger.Options{ApplicationVersion: version}}

			publication, err := publisher.Bootstrap(command.Context())
			if err != nil {
				return err
			}

			return json.NewEncoder(command.OutOrStdout()).Encode(struct {
				BaseSHA   string `json:"base_sha"`
				CommitSHA string `json:"commit_sha,omitempty"`
				Attempts  int    `json:"attempts"`
			}{
				BaseSHA: publication.Base.CommitSHA, CommitSHA: publication.CommitSHA,
				Attempts: publication.Attempts,
			})
		},
	}
	flags := command.Flags()

	flags.StringVar(&repository, "controller-repository", "clwsgruk/snapforge", "Controller repository as owner/name")
	flags.StringVar(&apiURL, "api-url", "https://api.github.com", "GitHub REST API base URL")
	flags.StringVar(&version, "application-version", "dev", "Publisher revision recorded in dashboard.json")

	return command
}

type directPublisherFlags struct {
	repository   string
	apiURL       string
	version      string
	githubOutput string
}

func (f *directPublisherFlags) bind(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&f.repository, "controller-repository", "clwsgruk/snapforge", "Controller repository as owner/name")
	flags.StringVar(&f.apiURL, "api-url", "https://api.github.com", "GitHub REST API base URL")
	flags.StringVar(&f.version, "application-version", "dev", "Publisher revision recorded in dashboard.json")
	flags.StringVar(&f.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
}

func (f directPublisherFlags) publisher(factory gitAPIFactory) (*ledger.Publisher, error) {
	token := os.Getenv("SNAPFORGE_PUBLISHER_TOKEN")
	if token == "" {
		return nil, errPublisherToken
	}

	api, err := factory(ledger.GitAPIOptions{Repository: f.repository, BaseURL: f.apiURL, Token: token})
	if err != nil {
		return nil, err
	}

	reader := databranch.Reader{Repository: f.repository}

	return &ledger.Publisher{
		API: api, Options: ledger.Options{ApplicationVersion: f.version},
		VerifyHead: func(ctx context.Context, sha string) error {
			return reader.VerifyCommit(ctx, api, sha)
		},
	}, nil
}

func newPublishResultCommand(factory gitAPIFactory) *cobra.Command {
	var (
		options directPublisherFlags
		handoff databranch.ResultHandoff
		phase   string
	)

	command := &cobra.Command{
		Use:   "publish-result",
		Short: "Verify and commit one trusted Actions result and return its durable receipt",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			publisher, err := options.publisher(factory)
			if err != nil {
				return err
			}

			handoff.Phase = databranch.ResultPhase(phase)

			receipt, err := publisher.PublishResult(command.Context(), handoff)
			if err != nil {
				return err
			}

			outputs := map[string]string{
				"confirmed-event-id": receipt.EventID, "accepted-outcome": string(receipt.Outcome),
				"commit-sha": receipt.CommitSHA, "child-id": receipt.ChildID,
				"accepted": strconv.FormatBool(receipt.Accepted),
			}

			return writePublicationOutputs(command, options.githubOutput, receipt, outputs, map[string]databranch.Matrix{"classifications": receipt.Classifications})
		},
	}
	options.bind(command)
	flags := command.Flags()
	flags.Int64Var(&handoff.ArtifactID, "artifact-id", 0, "Exact artifact ID from the producer job upload")
	flags.StringVar(&handoff.PayloadDigest, "payload-digest", "", "Exact SHA-256 of envelope.json with sha256: prefix")
	flags.StringVar(&handoff.OperationID, "operation-id", "", "Expected operation ID from the trusted caller")
	flags.StringVar(&phase, "phase", "", "Expected result phase (scan, classify, repair, stage, effect, decision, measure)")
	flags.Int64Var(&handoff.RunID, "producer-run-id", 0, "Outer GitHub Actions run ID")
	flags.IntVar(&handoff.RunAttempt, "producer-run-attempt", 0, "Attempt of the job that uploaded the artifact")
	requireFlags(command, "artifact-id", "payload-digest", "operation-id", "phase", "producer-run-id", "producer-run-attempt")

	return command
}

func newPlanMonitorCommand(factory gitAPIFactory) *cobra.Command {
	var (
		options       directPublisherFlags
		runID         int64
		attempt       int
		holdAdmission bool
		deferRepair   string
	)

	command := &cobra.Command{
		Use:   "plan-monitor",
		Short: "Admit bounded monitor repair and effect claims at the current data head",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			publisher, err := options.publisher(factory)
			if err != nil {
				return err
			}

			publisher.Options.HoldAdmission = holdAdmission

			publisher.Options.DeferredRepair, err = databranch.ParseDeferredRepair(deferRepair)
			if err != nil {
				return err
			}

			plan, err := publisher.PlanMonitor(command.Context(), runID, attempt)
			if err != nil {
				return err
			}

			outputs := map[string]string{
				"commit-sha": plan.CommitSHA, "already-owned": strconv.Itoa(plan.AlreadyOwned),
				"deferred": strconv.Itoa(plan.Deferred), "missing-verdict": strconv.Itoa(plan.MissingVerdict),
			}

			return writePublicationOutputs(command, options.githubOutput, plan, outputs, map[string]databranch.Matrix{"repairs": plan.Repairs, "effects": plan.Effects})
		},
	}
	options.bind(command)
	command.Flags().StringVar(&deferRepair, "defer-repair-for-pr", "", "Defer exactly one automatic repair while its upstream PR is observed open (operation-id=PR-URL)")
	command.Flags().BoolVar(&holdAdmission, "hold-admission", false, "Publish candidate work without reserving repairs or effects")
	command.Flags().Int64Var(&runID, "producer-run-id", 0, "Outer monitor Actions run ID")
	command.Flags().IntVar(&attempt, "producer-run-attempt", 0, "Current monitor Actions run attempt")
	requireFlags(command, "producer-run-id", "producer-run-attempt")

	return command
}

func newFinishMonitorCommand(factory gitAPIFactory) *cobra.Command {
	var (
		options directPublisherFlags
		actions *actionsContext
	)

	cmd := &cobra.Command{
		Use: "finish-monitor", Short: "Publish the end of remediation for the calling monitor attempt", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run, err := actions.run(cmd)
			if err != nil {
				return err
			}

			if run.Workflow != operation.MonitorWorkflow || run.Repository != options.repository {
				return fmt.Errorf("%w: completion requires the controller monitor workflow", operation.ErrInvalid)
			}

			publisher, err := options.publisher(factory)
			if err != nil {
				return err
			}

			sha, err := publisher.FinishMonitor(cmd.Context(), run.ID, run.Attempt)
			if err != nil {
				return err
			}

			output := map[string]string{"commit-sha": sha}

			return writePublicationOutputs(cmd, options.githubOutput, output, output, nil)
		},
	}
	options.bind(cmd)
	actions = bindRunFlags(cmd, operation.MonitorWorkflow, "", 1)

	return cmd
}

func writePublicationOutputs(command *cobra.Command, path string, payload any, outputs map[string]string, matrices map[string]databranch.Matrix) error {
	for key, matrix := range matrices {
		encoded, err := json.Marshal(matrix)
		if err != nil {
			return err
		}

		outputs[key] = string(encoded)
	}

	if err := workerprocess.AppendGitHubOutputs(githubOutputPath(command, path), outputs); err != nil {
		return err
	}

	return json.NewEncoder(command.OutOrStdout()).Encode(payload)
}

func newMeasureCommand(dependencies workerDependencies) *cobra.Command {
	var (
		outputPath    string
		githubOutput  string
		cloneURL      string
		workDirectory string
		actions       *actionsContext
	)

	command := &cobra.Command{
		Use:   "measure",
		Short: "Record data-branch size and snapshot fetch metrics",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			result, measureErr := measureBranch(command.Context(), dependencies, databranch.MeasureRequest{
				Repository: run.Repository, CloneURL: cloneURL, WorkDirectory: workDirectory,
			})

			envelope := databranch.MeasurementEnvelope(run, result, measureErr, nonNilNow(dependencies.now)())

			data, err := operation.Encode(envelope)
			if err != nil {
				return err
			}

			if err := workerprocess.WriteFile(outputPath, data); err != nil {
				return err
			}

			outputs := measureOutputs(result, envelope)
			outputs["payload-digest"] = operation.PayloadDigest(data)

			outputs["producer-attempt"] = strconv.Itoa(run.Attempt)
			if err := workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput), outputs); err != nil {
				return err
			}

			_ = workerprocess.AppendGitHubSummary(measureSummary(result, envelope)) // Summary attachment is best effort.

			return measureErr
		},
	}

	command.Flags().StringVar(&outputPath, "output", "measure-envelope.json", "Terminal measure envelope path")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions measurement output file (defaults to GITHUB_OUTPUT)")
	command.Flags().StringVar(&cloneURL, "clone-url", "", "Public data remote; defaults to the controller's GitHub URL")
	command.Flags().StringVar(&workDirectory, "work-dir", os.TempDir(), "Parent for the disposable bare data repository")
	actions = bindRunFlags(command, "measure.yml", "", 1)

	return command
}

func measureBranch(ctx context.Context, dependencies workerDependencies, request databranch.MeasureRequest) (databranch.MeasureResult, error) {
	client, err := dependencies.client()
	if err != nil {
		return databranch.MeasureResult{}, err
	}

	result, err := databranch.NewMeasurer(client, nil, nonNilNow(dependencies.now)).Measure(ctx, request)
	if err != nil {
		return databranch.MeasureResult{}, fmt.Errorf("measure data branch: %w", err)
	}

	return result, nil
}

func measureOutputs(result databranch.MeasureResult, envelope operation.Envelope) map[string]string {
	return map[string]string{
		"event-id": envelope.EventID, "data-sha": result.Measure.HeadSHA,
		"tree-bytes":              strconv.FormatInt(result.Measure.TreeBytes, 10),
		"dashboard-bytes":         strconv.FormatInt(result.Measure.DashboardBytes, 10),
		"reachable-history-bytes": strconv.FormatInt(result.Measure.ReachableHistoryBytes, 10),
		"weekly-growth-bytes":     strconv.FormatInt(result.Measure.WeeklyGrowthBytes, 10),
		"snapshot-over-limit":     strconv.FormatBool(result.Measure.SnapshotOverThreshold()),
		"history-over-limit":      strconv.FormatBool(result.Measure.HistoryOverThreshold()),
	}
}

func measureSummary(result databranch.MeasureResult, envelope operation.Envelope) string {
	const heading = "### Data-branch measurement\n\n"

	if envelope.Measure == nil {
		return fmt.Sprintf(heading+"Outcome **%s**", envelope.Outcome)
	}

	measure := *envelope.Measure

	return fmt.Sprintf(heading+"Data head `%s`\n\n"+
		"- Current tree size **%d bytes**\n"+
		"- Dashboard snapshot size **%d bytes**. Over 5 MiB **%t**.\n"+
		"- Reachable history size **%d bytes**. Over 250 MiB **%t**.\n"+
		"- Weekly growth **%d bytes**.",
		result.Measure.HeadSHA, measure.TreeBytes, measure.DashboardBytes, measure.SnapshotOverThreshold(),
		measure.ReachableHistoryBytes, measure.HistoryOverThreshold(), measure.WeeklyGrowthBytes)
}
