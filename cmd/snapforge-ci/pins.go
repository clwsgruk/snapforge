package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/clwsgruk/snapforge/internal/actionpins"
	"github.com/clwsgruk/snapforge/internal/github"
)

func newCheckActionPinsCommand() *cobra.Command {
	var checkout string

	cmd := &cobra.Command{
		Use:   "check-action-pins",
		Short: "Check workflow and composite dependencies for immutable pins",
		Long:  "Check workflow and composite dependencies for immutable pins and verify GitHub commits using GITHUB_TOKEN.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
			if err != nil {
				return fmt.Errorf("initialize commit verification with GITHUB_TOKEN: %w", err)
			}

			if err := actionpins.Check(cmd.Context(), checkout, client); err != nil {
				return err
			}

			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Actions dependencies are pinned")

			return err
		},
	}
	cmd.Flags().StringVar(&checkout, "checkout", ".", "Path to the controller checkout")

	return cmd
}
