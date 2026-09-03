package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"
)

type commandTree struct {
	configPath       string
	stateDirOverride string
	settings         settings
	loader           *configLoader
}

func newRootCommand() *cobra.Command {
	tree := &commandTree{loader: newConfigLoader()}
	root := &cobra.Command{
		Use:           "snapcrafters-monitor",
		Short:         "Monitor Snapcrafters GitHub workflows",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          noArgs,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			loaded, err := tree.loader.load(tree.configPath)
			if err != nil {
				return usageError(err.Error())
			}
			if command.Flags().Changed("state-dir") && tree.stateDirOverride == "" {
				return usageError("state-dir must not be empty")
			}
			tree.settings = loaded
			return nil
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
	root.SetFlagErrorFunc(func(command *cobra.Command, err error) error {
		return usageError(fmt.Sprintf("%s: %v", command.Name(), err))
	})
	root.PersistentFlags().StringVar(&tree.configPath, "config", "", "YAML configuration file")
	root.PersistentFlags().StringVar(&tree.stateDirOverride, "state-dir", "", "runtime state directory")
	root.AddCommand(
		tree.serveCommand(),
		tree.runCommand(),
		tree.healthcheckCommand(),
		tree.collectCommand(),
		tree.classifyCommand(),
		tree.decideCommand(),
		tree.actCommand(),
		tree.remediateCommand(),
		tree.filenameRemediateCommand(),
		tree.runSummaryCommand(),
	)
	return root
}

func (tree *commandTree) stateDir() string {
	if tree.stateDirOverride != "" {
		return filepath.Clean(tree.stateDirOverride)
	}
	return filepath.Clean(tree.settings.StateDir)
}
