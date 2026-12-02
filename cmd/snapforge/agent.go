package main

import (
	"os"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newAgentCommand() *cobra.Command {
	command := newCommandGroup("agent", "Set up and clean up the isolated Actions agent")
	command.Hidden = true
	command.AddCommand(newAgentPrepareCommand(), newAgentStartProviderCommand(), newAgentCleanupCommand())

	return command
}

func newAgentPrepareCommand() *cobra.Command {
	var workDir, purpose, digest, githubOutput string

	command := &cobra.Command{
		Use:   "prepare",
		Short: "Pull the pinned agent image and prepare isolated Docker networking",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := agent.PrepareSandbox(cmd.Context(), workDir, agent.Purpose(purpose), digest,
				os.Getenv("GITHUB_ACTOR"), os.Getenv("SNAPFORGE_REGISTRY_TOKEN"))
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(cmd, githubOutput), map[string]string{
				"image": settings.Image, "network": settings.Network,
				"provider-url": settings.ProviderURL, "proxy-url": settings.ProxyURL,
			})
		},
	}
	command.Long = command.Short + ". It reads GITHUB_ACTOR and SNAPFORGE_REGISTRY_TOKEN for the image pull."
	command.Flags().StringVar(&workDir, "work-dir", "", "Private sandbox state directory")
	command.Flags().StringVar(&purpose, "purpose", "", "Agent purpose (classify or remediate)")
	command.Flags().StringVar(&digest, "image-digest", "", "Published agent image SHA-256 digest")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "work-dir", "purpose", "image-digest")

	return command
}

func newAgentStartProviderCommand() *cobra.Command {
	var workDir, githubOutput string

	command := &cobra.Command{
		Use:   "start-provider",
		Short: "Start the provider gateway in a prepared agent sandbox",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			worker, err := os.Executable()
			if err != nil {
				return err
			}

			status, err := agent.StartSandboxProvider(cmd.Context(), workDir, worker, os.Getenv("SNAPFORGE_OPENROUTER_SECRET"))
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(cmd, githubOutput), map[string]string{"status": status})
		},
	}
	command.Long = command.Short + ". It reads the gateway credential from SNAPFORGE_OPENROUTER_SECRET."
	command.Flags().StringVar(&workDir, "work-dir", "", "Private sandbox state directory")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "work-dir")

	return command
}

func newAgentCleanupCommand() *cobra.Command {
	var workDir string

	command := &cobra.Command{
		Use:   "cleanup",
		Short: "Remove the Docker resources owned by an agent sandbox",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return agent.CleanupSandbox(cmd.Context(), workDir)
		},
	}
	command.Flags().StringVar(&workDir, "work-dir", "", "Private sandbox state directory")
	requireFlags(command, "work-dir")

	return command
}

func newAgentGatewayCommand() *cobra.Command {
	return newGatewayCommand("agent-gateway")
}

func newServeGatewayCommand() *cobra.Command {
	return newGatewayCommand("serve-gateway")
}

func newGatewayCommand(name string) *cobra.Command {
	var listen, credentialPath string

	command := &cobra.Command{
		Use:   name,
		Short: "Provide restricted OpenRouter access to the isolated agent",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return agent.ServeGateway(listen, credentialPath)
		},
	}
	command.Flags().StringVar(&listen, "listen", "127.0.0.1:8081", "Address reachable only by the isolated agent")
	command.Flags().StringVar(&credentialPath, "credential", "", "Private OpenRouter key file mounted in the gateway")
	requireFlags(command, "credential")

	return command
}
