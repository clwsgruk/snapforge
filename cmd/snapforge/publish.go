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
	errPublisherToken                  = errors.New("snapforge publish requires SNAPFORGE_PUBLISHER_TOKEN from the publisher App")
)

type gitAPIFactory func(ledger.GitAPIOptions) (*ledger.GitAPI, error)

func newPublishCommand(factory gitAPIFactory) *cobra.Command {
	var (
		repository, apiURL, version string
		bootstrap                   bool
	)

	command := &cobra.Command{
		Use:   "publish",
		Short: "Commit unacknowledged envelopes to the data branch",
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
	command.Flags().StringVar(&repository, "repository", "clwsgruk/snapforge", "controller repository as owner/name")
	command.Flags().StringVar(&apiURL, "api-url", "https://api.github.com", "GitHub REST API base URL")
	command.Flags().StringVar(&version, "application-version", "dev", "publisher revision recorded in dashboard.json")
	command.Flags().BoolVar(&bootstrap, "bootstrap", false, "create the independent data-only root commit; never replaces an existing branch")

	return command
}
