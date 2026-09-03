package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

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

func requirePositiveInts(values ...namedInt) error {
	for _, item := range values {
		if item.value <= 0 {
			return usageError(fmt.Sprintf("collect: %s must be positive", item.name))
		}
	}
	return nil
}
