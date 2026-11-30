package main

import (
	"github.com/spf13/cobra"
)

func newRootCommand() *cobra.Command {
	var configPath string

	root := &cobra.Command{
		Use:           "snapforge-dashboard",
		Short:         "Serve the local Snapforge dashboard",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			return run(command.Context(), cfg)
		},
	}
	root.Flags().StringVar(&configPath, "config", "", "YAML configuration file (required)")

	return root
}
