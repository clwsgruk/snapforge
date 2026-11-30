package main

import "github.com/spf13/cobra"

func choose[T any](command *cobra.Command, name string, flagValue, configured T) T {
	if command.Flags().Changed(name) {
		return flagValue
	}

	return configured
}

type namedInt struct {
	name  string
	value int
}
