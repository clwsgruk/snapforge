package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

var errNotImplemented = errors.New("not implemented")

// jobRoles are the worker subcommands, one per GitHub Actions job role.
var jobRoles = []struct{ name, short string }{
	{name: "scan", short: "Collect observations for one inventory batch"},
	{name: "reconcile", short: "Compare batch results with the manifest and route due work"},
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
