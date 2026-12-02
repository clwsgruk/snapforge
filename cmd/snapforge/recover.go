package main

import (
	"fmt"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newStateRecoverCommand(factory gitAPIFactory) *cobra.Command {
	var (
		options directPublisherFlags
		actions *actionsContext
	)

	command := &cobra.Command{
		Use: "recover", Short: "Publish provisional outcomes for abandoned owned operations", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			if run.Workflow != operation.MaintenanceWorkflow || run.Repository != options.repository {
				return fmt.Errorf("%w: recovery requires the controller maintenance workflow", operation.ErrInvalid)
			}

			publisher, err := options.publisher(factory)
			if err != nil {
				return err
			}

			receipt, err := publisher.RecoverClaims(command.Context(), run.ID, run.Attempt)
			if err != nil {
				return err
			}

			// The Actions summary is best effort. The recovery receipt is durable.
			_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Failure recovery\n\n"+
				"Recovered **%d** of **%d** outstanding operations. **%d** still await reconciliation.\n\n"+
				"Metadata lookups unavailable or inconsistent **%d**. Data head inspected `%s`.\n",
				len(receipt.EventIDs), receipt.Outstanding, receipt.Awaiting, receipt.LookupIssues, receipt.InspectedHead))

			return writePublicationOutputs(command, options.githubOutput, receipt, map[string]string{
				"commit-sha": receipt.CommitSHA, "recovered": strconv.Itoa(len(receipt.EventIDs)),
			}, nil)
		},
	}
	options.bind(command)
	actions = bindRunFlags(command, operation.MaintenanceWorkflow, "", 1)

	return command
}
