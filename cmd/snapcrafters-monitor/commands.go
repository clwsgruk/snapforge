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
	t := &commandTree{loader: newConfigLoader()}
	root := &cobra.Command{
		Use:           "snapcrafters-monitor",
		Short:         "Monitor Snapcrafters GitHub workflows",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          noArgs,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			loaded, err := t.loader.load(t.configPath)
			if err != nil {
				return usageError(err.Error())
			}
			if command.Flags().Changed("state-dir") && t.stateDirOverride == "" {
				return usageError("state-dir must not be empty")
			}
			root := loaded.StateDir
			if t.stateDirOverride != "" {
				root = filepath.Clean(t.stateDirOverride)
			}
			if command.Name() == "runner" {
				// The host runner is deliberately outside the application-state
				// boundary. It consumes only its static profile and path config.
				loaded.StateDir = root
				t.settings = loaded
				return nil
			}
			loaded, err = t.loader.prepareState(loaded, root, command.Name() != "healthcheck")
			if err != nil {
				return usageError(err.Error())
			}
			t.settings = loaded
			return nil
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
	root.SetFlagErrorFunc(func(command *cobra.Command, err error) error {
		return usageError(fmt.Sprintf("%s: %v", command.Name(), err))
	})
	root.PersistentFlags().StringVar(&t.configPath, "config", "", "YAML configuration file")
	root.PersistentFlags().StringVar(&t.stateDirOverride, "state-dir", "", "runtime state directory")
	root.AddCommand(
		t.serveCommand(),
		t.runCommand(),
		t.retryExecutionCommand(),
		t.healthcheckCommand(),
		t.runnerCommand(),
	)
	return root
}

func (t *commandTree) stateDir() string {
	if t.stateDirOverride != "" {
		return filepath.Clean(t.stateDirOverride)
	}
	return filepath.Clean(t.settings.StateDir)
}
