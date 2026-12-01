package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long:  "Help provides help for any command in the application.\nSimply type snapforge help [path to command] for full details.",
		RunE: func(command *cobra.Command, args []string) error {
			target, remaining, err := command.Root().Find(args)
			if err != nil || len(remaining) != 0 {
				return fmt.Errorf("unknown help command at position %d (run snapforge help to list commands)", len(args)-len(remaining)+1)
			}

			target.InitDefaultHelpFlag()
			target.InitDefaultVersionFlag()

			return target.Help()
		},
	}
}

func showCommandHelp(command *cobra.Command, _ []string) error {
	return command.Help()
}
