package main

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/action"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/classification"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/collection"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/decision"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/remediation"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/runsummary"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/workflowrepair"
	"github.com/clwsgruk/snapcrafters-monitor/internal/github"
	"github.com/spf13/cobra"
)

func (t *commandTree) collectCommand() *cobra.Command {
	var dryRun bool
	var tokenatorRepository, tokenatorPath string
	var failedLogLines, failedAnnotationLimit, runsPerRepository, workflowRunsPerWorkflow, repositoryConcurrency int
	command := &cobra.Command{
		Use:   "collect",
		Short: "Collect GitHub facts and write one observation",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			options := collection.Options{
				StateDir:                t.stateDir(),
				TokenatorRepository:     choose(command, "tokenator-repo", tokenatorRepository, t.settings.TokenatorRepository),
				TokenatorPath:           choose(command, "tokenator-path", tokenatorPath, t.settings.TokenatorPath),
				FailedLogLines:          choose(command, "failed-log-max-lines", failedLogLines, t.settings.FailedLogLines),
				FailedAnnotationLimit:   choose(command, "failed-annotation-limit", failedAnnotationLimit, t.settings.FailedAnnotationLimit),
				RunsPerRepository:       choose(command, "runs-per-repo", runsPerRepository, t.settings.RunsPerRepository),
				WorkflowRunsPerWorkflow: choose(command, "workflow-runs-per-workflow", workflowRunsPerWorkflow, t.settings.WorkflowRunsPerWorkflow),
				RepositoryConcurrency:   choose(command, "repository-concurrency", repositoryConcurrency, t.settings.RepositoryConcurrency),
				DryRun:                  dryRun,
			}
			if err := requirePositiveInts(
				namedInt{name: "failed-log-max-lines", value: options.FailedLogLines},
				namedInt{name: "failed-annotation-limit", value: options.FailedAnnotationLimit},
				namedInt{name: "runs-per-repo", value: options.RunsPerRepository},
				namedInt{name: "workflow-runs-per-workflow", value: options.WorkflowRunsPerWorkflow},
				namedInt{name: "repository-concurrency", value: options.RepositoryConcurrency},
			); err != nil {
				return err
			}
			github, err := github.New()
			if err != nil {
				return err
			}
			path, err := collection.New(github).Collect(command.Context(), options)
			if err != nil {
				return err
			}
			prefix := "observation written: "
			if dryRun {
				prefix = "dry-run observation written: "
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), prefix+path)
			return err
		},
	}
	command.Flags().BoolVar(&dryRun, "dry-run", false, "collect without authorizing subsequent writes")
	command.Flags().StringVar(&tokenatorRepository, "tokenator-repo", "", "Tokenator repository")
	command.Flags().StringVar(&tokenatorPath, "tokenator-path", "", "Tokenator inventory path")
	command.Flags().IntVar(&failedLogLines, "failed-log-max-lines", 0, "maximum failed-log lines")
	command.Flags().IntVar(&failedAnnotationLimit, "failed-annotation-limit", 0, "maximum failed annotations")
	command.Flags().IntVar(&runsPerRepository, "runs-per-repo", 0, "repository run fetch limit")
	command.Flags().IntVar(&workflowRunsPerWorkflow, "workflow-runs-per-workflow", 0, "workflow run fetch limit")
	command.Flags().IntVar(&repositoryConcurrency, "repository-concurrency", 0, "maximum concurrent repository scans")
	return command
}

func (t *commandTree) classifyCommand() *cobra.Command {
	var model, ignoredPrompt string
	var timeoutSeconds int
	var reuseCache bool
	command := &cobra.Command{
		Use:   "classify OBSERVATION",
		Short: "Classify findings with deterministic rules and the configured agent",
		Args:  onePath("observation JSON"),
		RunE: func(command *cobra.Command, args []string) error {
			seconds := choose(command, "timeout-seconds", timeoutSeconds, int(t.settings.ClassifierTimeout/time.Second))
			if seconds <= 0 {
				return usageError("classify: timeout-seconds must be positive")
			}
			result, err := classification.Run(command.Context(), classification.Options{
				ObservationPath: args[0], StateDir: t.stateDir(),
				Model: choose(command, "model", model, t.settings.Model),
				Agent: t.settings.Agent, AgentHome: t.settings.AgentHome, Launcher: t.settings.Launcher,
				Timeout:    time.Duration(seconds) * time.Second,
				ReuseCache: reuseCache,
			})
			if err != nil {
				return err
			}
			for _, path := range result.Written {
				if _, err := fmt.Fprintln(command.OutOrStdout(), "classification written: "+path); err != nil {
					return err
				}
			}
			for _, path := range result.Reused {
				if _, err := fmt.Fprintln(command.OutOrStdout(), "classification reused: "+path); err != nil {
					return err
				}
			}
			if len(result.Written)+len(result.Reused) == 0 {
				_, err = fmt.Fprintln(command.OutOrStdout(), "no findings to classify in "+args[0])
				return err
			}
			return nil
		},
	}
	command.Flags().StringVar(&model, "model", "", "coding-agent model")
	command.Flags().IntVar(&timeoutSeconds, "timeout-seconds", 0, "classifier timeout in seconds")
	command.Flags().StringVar(&ignoredPrompt, "prompt", "", "deprecated compatibility option")
	_ = command.Flags().MarkDeprecated("prompt", "the embedded classification contract is authoritative") // The flag is declared immediately above.
	command.Flags().BoolVar(&reuseCache, "reuse-cache", false, "reuse valid unchanged classifications")
	return command
}

func (t *commandTree) decideCommand() *cobra.Command {
	var reuseCache bool
	command := &cobra.Command{
		Use:   "decide CLASSIFICATION",
		Short: "Apply deterministic guardrails to one classification",
		Args:  onePath("classification JSON"),
		RunE: func(command *cobra.Command, args []string) error {
			result, err := decision.DecideFile(args[0], t.stateDir(), reuseCache)
			if err != nil {
				return err
			}
			encoded, err := json.MarshalIndent(result.Plan, "", "  ")
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(command.OutOrStdout(), string(encoded)); err != nil {
				return err
			}
			status := "action plan written: "
			if result.Reused {
				status = "action plan reused: "
			}
			_, err = fmt.Fprintln(command.ErrOrStderr(), status+result.Path)
			return err
		},
	}
	command.Flags().BoolVar(&reuseCache, "reuse-cache", false, "reuse a valid safe action plan")
	return command
}

func (t *commandTree) actCommand() *cobra.Command {
	var dryRun, writeActions bool
	command := &cobra.Command{
		Use:   "act ACTION_PLAN",
		Short: "Validate and optionally execute one action plan",
		Args:  onePath("action plan JSON"),
		RunE: func(command *cobra.Command, args []string) error {
			plan, err := action.LoadPlan(args[0], command.InOrStdin(), t.stateDir())
			if err != nil {
				return usageError("act: " + err.Error())
			}
			mode := action.DryRun
			var client action.GitHubWriter
			if writeActions {
				mode = action.WriteActions
				client, err = github.New()
				if err != nil {
					return err
				}
			}
			result, err := action.Execute(command.Context(), plan, t.stateDir(), mode, client)
			if err != nil {
				return usageError("act: " + err.Error())
			}
			encoded, err := json.Marshal(result.Record)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(command.OutOrStdout(), string(encoded)); err != nil {
				return err
			}
			if result.ExitCode != 0 {
				return commandError{code: result.ExitCode}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&dryRun, "dry-run", false, "record intent without a GitHub write")
	command.Flags().BoolVar(&writeActions, "write-actions", false, "execute guarded workflow actions")
	command.MarkFlagsMutuallyExclusive("dry-run", "write-actions")
	return command
}

func (t *commandTree) remediateCommand() *cobra.Command {
	var options remediation.Options
	var reuseCache bool
	command := &cobra.Command{
		Use:   "remediate",
		Short: "Prepare or execute one evidence-backed remediation",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			options.StateDir = t.stateDir()
			options.Agent = t.settings.Agent
			options.AgentHome = t.settings.AgentHome
			options.Model = t.settings.Model
			options.Launcher = t.settings.Launcher
			stdout, stderr, code, err := remediation.Run(command.Context(), options)
			if _, writeErr := fmt.Fprint(command.OutOrStdout(), stdout); writeErr != nil {
				return writeErr
			}
			if _, writeErr := fmt.Fprint(command.ErrOrStderr(), stderr); writeErr != nil {
				return writeErr
			}
			if err != nil {
				return commandError{message: "remediate: " + err.Error(), code: code}
			}
			if code != 0 {
				return commandError{code: code}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&options.Execute, "execute", false, "execute the coding-agent remediation")
	command.Flags().BoolVar(&options.WritePullRequests, "write-prs", false, "allow the approved PR write path")
	command.Flags().StringVar(&options.Repository, "repo", "", "target repository")
	command.Flags().StringVar(&options.ClassificationPath, "classification", "", "classification JSON path")
	command.Flags().StringVar(&options.ActionPlanPath, "action-plan", "", "action plan JSON path")
	command.Flags().StringArrayVar(&options.LogPaths, "log", nil, "failed log path (repeatable)")
	command.Flags().StringArrayVar(&options.ContextPaths, "context-file", nil, "context path (repeatable)")
	command.Flags().StringVar(&options.RunURL, "run-url", "", "source workflow URL")
	command.Flags().StringVar(&options.WorkflowRole, "workflow-role", "", "workflow role")
	command.Flags().StringVar(&options.OutputPrompt, "output-prompt", "", "write the assembled prompt")
	command.Flags().BoolVar(&reuseCache, "reuse-cache", false, "retained compatibility option")
	_ = command.Flags().MarkDeprecated("reuse-cache", "service snapshots supersede remediation prompt caching") // The flag is declared immediately above.
	return command
}

func (t *commandTree) filenameRemediateCommand() *cobra.Command {
	var observationPath string
	var dryRun, writePullRequests bool
	command := &cobra.Command{
		Use:   "filename-remediate",
		Short: "Open deterministic PRs for canonical workflow filenames",
		Args:  noArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			result, err := workflowrepair.Run(command.Context(), workflowrepair.Options{
				StateDir: t.stateDir(), ObservationPath: observationPath, WritePullRequests: writePullRequests,
			})
			if err != nil {
				return err
			}
			encoded, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), string(encoded))
			return err
		},
	}
	command.Flags().StringVar(&observationPath, "observation", "", "observation JSON path")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "prepare records without creating PRs")
	command.Flags().BoolVar(&writePullRequests, "write-prs", false, "create approved filename PRs")
	command.MarkFlagsMutuallyExclusive("dry-run", "write-prs")
	return command
}

func (t *commandTree) runSummaryCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run-summary RUN",
		Short: "Format one monitor run summary for cron output",
		Args:  onePath("run JSON"),
		RunE: func(command *cobra.Command, args []string) error {
			run, err := runsummary.Load(args[0], command.InOrStdin())
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(command.OutOrStdout(), runsummary.Format(run))
			return err
		},
	}
}
