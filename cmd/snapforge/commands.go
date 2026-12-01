package main

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func newRootCommand() *cobra.Command {
	return newRootCommandWithAPI(defaultGitAPIFactory)
}

func newRootCommandWithAPI(factory gitAPIFactory) *cobra.Command {
	return newRootCommandWithDependenciesAndAPI(defaultWorkerDependencies(), factory)
}

func newRootCommandWithDependencies(dependencies workerDependencies) *cobra.Command {
	return newRootCommandWithDependenciesAndAPI(dependencies, defaultGitAPIFactory)
}

func newRootCommandWithDependenciesAndAPI(dependencies workerDependencies, factory gitAPIFactory) *cobra.Command {
	root := &cobra.Command{
		Use:           "snapforge",
		Short:         "Run Snapforge GitHub Actions jobs",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}

	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(
		newScanGroupCommand(dependencies),
		newClassifyCommand(dependencies),
		newRepairGroupCommand(dependencies),
		newActionCommand(dependencies),
		newDispatchCommand(dependencies),
		newStateCommand(dependencies, factory),
		newRecoverCommand(dependencies),
		newServeGatewayCommand(),
		newVersionCommand(),
	)

	legacyCommands := []*cobra.Command{
		newDiscoverCommand(dependencies), newReconcileCommand(dependencies),
		newSweepCommand(dependencies), newMeasureCommand(dependencies), newDecisionCommand(dependencies),
		newApplyCommand(dependencies), newValidateCommand(), newAgentGatewayCommand(),
		newPublishCommand(factory), newRouteRepairsCommand(), newStageRepairCommand(),
		newRouteAutomaticEffectsCommand(dependencies), newAutomaticApplyCommand(dependencies),
		newRouteClassificationsCommand(),
	}

	for _, legacy := range legacyCommands {
		legacy.Hidden = true
		root.AddCommand(legacy)
	}

	return root
}

func newStateCommand(dependencies workerDependencies, factory gitAPIFactory) *cobra.Command {
	command := newCommandGroup("state", "Publish or measure data-branch state")
	command.AddCommand(newStatePublishCommand(factory), newStateBootstrapCommand(factory), newMeasureCommand(dependencies))

	return command
}

func newCommandGroup(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
}

// keepLegacyGroup accepts the previous flags on command names that now open
// a group. Child commands define their own flags.
func keepLegacyGroup(group, legacy *cobra.Command) *cobra.Command {
	group.Args = legacy.Args

	legacy.Flags().VisitAll(func(flag *pflag.Flag) {
		compatibilityFlag := *flag
		compatibilityFlag.Hidden = true
		compatibilityFlag.Annotations = nil
		group.Flags().AddFlag(&compatibilityFlag)
	})

	group.RunE = func(command *cobra.Command, args []string) error {
		if command.Flags().NFlag() == 0 {
			return command.Help()
		}

		command.Flags().Visit(func(flag *pflag.Flag) {
			if legacyFlag := legacy.Flags().Lookup(flag.Name); legacyFlag != nil {
				legacyFlag.Changed = true
			}
		})

		if err := legacy.ValidateRequiredFlags(); err != nil {
			return err
		}

		if err := legacy.ValidateFlagGroups(); err != nil {
			return err
		}

		return legacy.RunE(command, args)
	}

	return group
}
