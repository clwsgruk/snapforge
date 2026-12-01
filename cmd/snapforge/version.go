package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

var releaseVersion = "dev"

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the worker version",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(command.OutOrStdout(), releaseVersion)

			return err
		},
	}
}
