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
		newStatePublishCommand(factory), newStateConfirmCommand(dependencies),
		newStateBootstrapCommand(factory), newMeasureCommand(dependencies),
		newPublishResultCommand(factory), newPlanMonitorCommand(factory), newStateRecoverCommand(factory),
	)

	command.AddCommand(newMonitorReportCommand(dependencies))

	return command
}

func newPublishCommand(factory gitAPIFactory) *cobra.Command {
	return newPublisherCommand(factory, "publish", "Commit unacknowledged envelopes to the data branch", false, true)
}

func newStatePublishCommand(factory gitAPIFactory) *cobra.Command {
	return newPublisherCommand(factory, "publish", "Commit unacknowledged envelopes to the data branch", false, false)
}

func newStateBootstrapCommand(factory gitAPIFactory) *cobra.Command {
	return newPublisherCommand(factory, "bootstrap", "Create the initial data branch", true, false)
}

func newStateConfirmCommand(dependencies workerDependencies) *cobra.Command {
	var (
		receipt      ledger.ProducerReceipt
		githubOutput string
	)

	command := &cobra.Command{
		Use:   "confirm",
		Short: "Confirm one accepted producer event on the verified data branch",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := confirmProducer(command.Context(), dependencies, receipt); err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput),
				map[string]string{"confirmed-event-id": receipt.EventID})
		},
	}
	command.Flags().StringVar(&receipt.EventID, "event-id", "", "Accepted producer event ID to confirm")
	command.Flags().StringVar(&receipt.Repository, "controller-repository", os.Getenv("GITHUB_REPOSITORY"), "Controller repository (defaults to GITHUB_REPOSITORY)")
	command.Flags().Int64Var(&receipt.RunID, "producer-run-id", 0, "Actions run ID that produced the event")
	command.Flags().IntVar(&receipt.RunAttempt, "producer-run-attempt", 0, "Actions run attempt that produced the event")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions confirmation output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "event-id", "producer-run-id", "producer-run-attempt")

	return command
}

func confirmProducer(ctx context.Context, dependencies workerDependencies, receipt ledger.ProducerReceipt) error {
	if err := receipt.Validate(); err != nil {
		return err
	}

	token := os.Getenv("SNAPFORGE_PUBLISHER_TOKEN")
	if token == "" {
		return errPublisherToken
	}

	client, err := dependencies.clientWithToken(token)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	reader := databranch.Reader{Repository: receipt.Repository}

	sha, err := reader.ResolveTrusted(ctx, client)
	if err != nil {
		return fmt.Errorf("resolve trusted data revision for producer confirmation: %w", err)
	}

	return receipt.Confirm(ctx, client, sha)
}

func newPublisherCommand(factory gitAPIFactory, use, short string, bootstrap, legacy bool) *cobra.Command {
	var repository, apiURL, version string

	command := &cobra.Command{
		Use:   use,
		Short: short,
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

			var publication ledger.Publication
			if bootstrap {
				publication, err = publisher.Bootstrap(command.Context())
			} else {
				publication, err = publisher.Drain(command.Context(), ledger.Collector{API: api})
			}

			if err != nil {
				return err
			}

			return json.NewEncoder(command.OutOrStdout()).Encode(struct {
				BaseSHA      string `json:"base_sha"`
				CommitSHA    string `json:"commit_sha,omitempty"`
				Acknowledged int    `json:"acknowledged"`
				Attempts     int    `json:"attempts"`
			}{
				BaseSHA: publication.Base.CommitSHA, CommitSHA: publication.CommitSHA,
				Acknowledged: len(publication.Acknowledged), Attempts: publication.Attempts,
			})
		},
	}
	flags := command.Flags()

	repositoryFlag := "controller-repository"
	if legacy {
		repositoryFlag = "repository"

		flags.BoolVar(&bootstrap, "bootstrap", false, "Create the independent data-only root commit")
	}

	flags.StringVar(&repository, repositoryFlag, "clwsgruk/snapforge", "Controller repository as owner/name")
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
		handoff ledger.ResultHandoff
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

			handoff.Phase = ledger.ResultPhase(phase)

			receipt, err := publisher.PublishResult(command.Context(), handoff)
			if err != nil {
				return err
			}

			outputs := map[string]string{
				"confirmed-event-id": receipt.EventID, "accepted-outcome": string(receipt.Outcome),
				"commit-sha": receipt.CommitSHA, "child-id": receipt.ChildID,
				"accepted": strconv.FormatBool(receipt.Accepted),
			}

			return writePublicationOutputs(command, options.githubOutput, receipt, outputs, map[string]ledger.Matrix{"classifications": receipt.Classifications})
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
		options directPublisherFlags
		runID   int64
		attempt int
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

			plan, err := publisher.PlanMonitor(command.Context(), runID, attempt)
			if err != nil {
				return err
			}

			outputs := map[string]string{
				"commit-sha": plan.CommitSHA, "already-owned": strconv.Itoa(plan.AlreadyOwned),
				"deferred": strconv.Itoa(plan.Deferred), "missing-verdict": strconv.Itoa(plan.MissingVerdict),
			}

			return writePublicationOutputs(command, options.githubOutput, plan, outputs, map[string]ledger.Matrix{"repairs": plan.Repairs, "effects": plan.Effects})
		},
	}
	options.bind(command)
	command.Flags().Int64Var(&runID, "producer-run-id", 0, "Outer monitor Actions run ID")
	command.Flags().IntVar(&attempt, "producer-run-attempt", 0, "Current monitor Actions run attempt")
	requireFlags(command, "producer-run-id", "producer-run-attempt")

	return command
}

func writePublicationOutputs(command *cobra.Command, path string, payload any, outputs map[string]string, matrices map[string]ledger.Matrix) error {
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
		"event-id": envelope.EventID, "data-sha": result.HeadSHA,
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
		result.HeadSHA, measure.TreeBytes, measure.DashboardBytes, measure.SnapshotOverThreshold(),
		measure.ReachableHistoryBytes, measure.HistoryOverThreshold(), measure.WeeklyGrowthBytes)
}
