package main

import "github.com/spf13/cobra"

func showCommandHelp(command *cobra.Command, _ []string) error {
	return command.Help()
}
