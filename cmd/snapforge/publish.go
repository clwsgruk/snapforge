package main

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/spf13/cobra"
)

var (
	defaultGitAPIFactory gitAPIFactory = ledger.NewGitAPI
	errPublisherToken                  = errors.New("SNAPFORGE_PUBLISHER_TOKEN from the publisher App is required")
)

type gitAPIFactory func(ledger.GitAPIOptions) (*ledger.GitAPI, error)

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
