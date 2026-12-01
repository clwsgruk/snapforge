package main

import (
	"errors"
	"os"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

var (
	errActionsRunRepository = errors.New("run repository must be owner/name (--run-repository or GITHUB_REPOSITORY)")
	errActionsRunID         = errors.New("run ID must be a positive integer (--run-id or GITHUB_RUN_ID)")
	errActionsRunAttempt    = errors.New("run attempt must be a positive integer (--run-attempt or GITHUB_RUN_ATTEMPT)")
	errGitHubRunID          = errors.New("GITHUB_RUN_ID must be a positive integer")
	errGitHubRunAttempt     = errors.New("GITHUB_RUN_ATTEMPT must be a positive integer")
)

type actionsRunOverrides struct {
	Repository bool
	ID         bool
	Attempt    bool
}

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

	return resolveActionsRun(ac.values, actionsRunOverrides{
		Repository: flags.Changed("run-repository"),
		ID:         flags.Changed("run-id"),
		Attempt:    flags.Changed("run-attempt"),
	})
}

func resolveActionsRun(values operation.Run, overrides actionsRunOverrides) (operation.Run, error) {
	if repository := os.Getenv("GITHUB_REPOSITORY"); !overrides.Repository && repository != "" {
		values.Repository = repository
	}

	if !operation.ValidRepository(values.Repository) {
		return operation.Run{}, errActionsRunRepository
	}

	id, err := resolveActionsRunID(values.ID, overrides.ID)
	if err != nil {
		return operation.Run{}, err
	}

	attempt, err := actionsRunAttempt(values.Attempt, overrides.Attempt)
	if err != nil {
		return operation.Run{}, err
	}

	values.ID = id
	values.Attempt = attempt

	return values, nil
}

func resolveActionsRunID(id int64, override bool) (int64, error) {
	if raw := os.Getenv("GITHUB_RUN_ID"); !override && raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 {
			return 0, errGitHubRunID
		}

		id = parsed
	}

	if id < 1 {
		return 0, errActionsRunID
	}

	return id, nil
}

func actionsRunAttempt(attempt int, override bool) (int, error) {
	if raw := os.Getenv("GITHUB_RUN_ATTEMPT"); !override && raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return 0, errGitHubRunAttempt
		}

		attempt = parsed
	}

	if attempt < 1 {
		return 0, errActionsRunAttempt
	}

	return attempt, nil
}

func githubOutputPath(cmd *cobra.Command, explicitPath string) string {
	if cmd.Flags().Changed("github-output") {
		return explicitPath
	}

	return os.Getenv("GITHUB_OUTPUT")
}
