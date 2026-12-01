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
	command.AddCommand(newStatePublishCommand(factory), newStateBootstrapCommand(factory), newMeasureCommand(dependencies))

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
			if err := workerprocess.WriteEnvelope(outputPath, envelope); err != nil {
				return err
			}

			if err := workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput), measureOutputs(result, envelope)); err != nil {
				return err
			}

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
