package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

var errNotImplemented = errors.New("not implemented")

// jobRoles are the worker roles owned by later packets that remain stubs.
var jobRoles = []struct{ name, short string }{
	{name: "repair", short: "Run the bounded agent repair loop for a finding"},
	{name: "validate", short: "Run parity validators on an exact repair candidate"},
	{name: "apply", short: "Perform one guarded target-repository effect"},
	{name: "sweep", short: "Recover unreported worker outcomes"},
	{name: "measure", short: "Record data-branch size and snapshot fetch metrics"},
}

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

	root.AddCommand(newDiscoverCommand(dependencies), newScanCommand(dependencies), newReconcileCommand(dependencies))

	for _, role := range jobRoles {
		root.AddCommand(&cobra.Command{
			Use:   role.name,
			Short: role.short,
			Args:  cobra.NoArgs,
			RunE: func(command *cobra.Command, _ []string) error {
				return fmt.Errorf("snapforge %s: %w", command.Name(), errNotImplemented)
			},
		})
	}

	root.AddCommand(newPublishCommand(factory))

	return root
}
