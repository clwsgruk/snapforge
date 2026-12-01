package main

import (
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

type actionsContext struct {
	values operation.Run
}

func bindRunFlags(cmd *cobra.Command, workflowDefault, repositoryDefault string, attemptDefault int) *actionsContext {
	ac := &actionsContext{}
	flags := cmd.Flags()
	flags.StringVar(&ac.values.Repository, "run-repository", repositoryDefault, "Actions run repository (defaults to GITHUB_REPOSITORY)")
	flags.StringVar(&ac.values.Workflow, "workflow", workflowDefault, "Producer workflow file name")
	flags.Int64Var(&ac.values.ID, "run-id", 0, "Actions run ID (defaults to GITHUB_RUN_ID)")
	flags.IntVar(&ac.values.Attempt, "run-attempt", attemptDefault, "Actions run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	flags.Int64Var(&ac.values.JobID, "job-id", 0, "Actions job ID, when known")

	return ac
}

func (ac *actionsContext) run(cmd *cobra.Command) (operation.Run, error) {
	flags := cmd.Flags()

	return workerprocess.ResolveRun(ac.values, workerprocess.RunOverrides{
		Repository: flags.Changed("run-repository"),
		ID:         flags.Changed("run-id"),
		Attempt:    flags.Changed("run-attempt"),
	})
}

func githubOutputPath(cmd *cobra.Command, explicitPath string) string {
	return workerprocess.OutputPath(explicitPath, cmd.Flags().Changed("github-output"))
}
