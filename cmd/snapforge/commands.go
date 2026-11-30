package main

import "github.com/spf13/cobra"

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

	root.AddCommand(
		newDiscoverCommand(dependencies), newScanCommand(dependencies), newReconcileCommand(dependencies),
		newSweepCommand(dependencies), newMeasureCommand(dependencies), newDecisionCommand(dependencies),
		newApplyCommand(dependencies), newRepairCommand(dependencies), newValidateCommand(), newAgentGatewayCommand(),
		newPublishCommand(factory), newRouteRepairsCommand(), newStageRepairCommand(),
		newRouteAutomaticEffectsCommand(dependencies), newAutomaticApplyCommand(dependencies),
		newClassifyCommand(dependencies), newRouteClassificationsCommand(),
	)

	return root
}
