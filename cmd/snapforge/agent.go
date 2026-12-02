package main

import (
	"errors"
	"os"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newAgentCommand() *cobra.Command {
	command := newCommandGroup("agent", "Prepare and clean up the Actions agent")
	command.Hidden = true
	command.AddCommand(newAgentPullCommand(), newAgentCredentialCommand(), newAgentCleanupCommand())

	return command
}

func newAgentPullCommand() *cobra.Command {
	var workDir, digest, githubOutput string

	command := &cobra.Command{
		Use: "pull", Short: "Pull the trusted agent image by digest", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			image, err := agent.PullImage(cmd.Context(), workDir, digest, os.Getenv("GITHUB_ACTOR"), os.Getenv("SNAPFORGE_REGISTRY_TOKEN"))
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(cmd, githubOutput), map[string]string{"image": image})
		},
	}
	command.Long = command.Short + ". It reads GITHUB_ACTOR and SNAPFORGE_REGISTRY_TOKEN for the image pull."
	command.Flags().StringVar(&workDir, "work-dir", "", "Private job directory")
	command.Flags().StringVar(&digest, "image-digest", "", "Published agent image SHA-256 digest")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "work-dir", "image-digest")

	return command
}

func newAgentCredentialCommand() *cobra.Command {
	var workDir, githubOutput string

	command := &cobra.Command{
		Use: "credential", Short: "Write the private OpenRouter credential mount", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ready, err := agent.PrepareCredential(workDir, os.Getenv("SNAPFORGE_OPENROUTER_SECRET"))
			if err != nil {
				return err
			}

			status := "missing"
			if ready {
				status = "ready"
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(cmd, githubOutput), map[string]string{"status": status})
		},
	}
	command.Long = command.Short + ". It reads the key from SNAPFORGE_OPENROUTER_SECRET."
	command.Flags().StringVar(&workDir, "work-dir", "", "Private job directory")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "work-dir")

	return command
}

func newAgentCleanupCommand() *cobra.Command {
	var workDir string

	command := &cobra.Command{
		Use: "cleanup", Short: "Remove the job's agent containers and credential", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return agent.Cleanup(cmd.Context(), workDir)
		},
	}
	command.Flags().StringVar(&workDir, "work-dir", "", "Private job directory")
	requireFlags(command, "work-dir")

	return command
}

type agentSetupFlags struct {
	imageOutcome, credentialOutcome, credentialStatus string
}

func (o *agentSetupFlags) bind(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&o.imageOutcome, "agent-image-outcome", "", "Actions image pull step outcome")
	flags.StringVar(&o.credentialOutcome, "agent-credential-outcome", "", "Actions key preparation step outcome")
	flags.StringVar(&o.credentialStatus, "agent-credential-status", "", "OpenRouter key preparation status (ready or missing)")
	cmd.MarkFlagsRequiredTogether("agent-image-outcome", "agent-credential-outcome", "agent-credential-status")
}

func (o agentSetupFlags) outcome() (operation.Outcome, error) {
	switch operation.StepOutcome(o.imageOutcome) {
	case "":
		return "", nil
	case operation.StepFailure:
		return operation.OutcomeAgentImagePullFailed, nil
	case operation.StepCancelled, operation.StepSkipped:
		return operation.OutcomeWorkerError, nil
	case operation.StepSuccess:
	default:
		return "", errors.New("invalid agent image pull step outcome")
	}

	switch operation.StepOutcome(o.credentialOutcome) {
	case operation.StepFailure, operation.StepCancelled, operation.StepSkipped:
		return operation.OutcomeWorkerError, nil
	case operation.StepSuccess:
	default:
		return "", errors.New("invalid agent credential step outcome")
	}

	switch o.credentialStatus {
	case "ready":
		return "", nil
	case "missing":
		return operation.OutcomeProviderKeyMissing, nil
	default:
		return "", errors.New("invalid agent credential status")
	}
}
