package main

import (
	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/spf13/cobra"
)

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
