package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

var errNotImplemented = errors.New("not implemented")

func newRootCommand() *cobra.Command {
	var configPath string

	root := &cobra.Command{
		Use:           "snapforge-dashboard",
		Short:         "Serve the local Snapforge dashboard",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return fmt.Errorf("snapforge-dashboard: %w", errNotImplemented)
		},
	}
	root.Flags().StringVar(&configPath, "config", "", "YAML configuration file")

	return root
}
