package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/release"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newReleaseCommand() *cobra.Command {
	source := release.Source{}

	command := &cobra.Command{
		Use:   "release",
		Short: "Check and assemble a Snapforge release",
		Args:  cobra.NoArgs,
	}
	command.PersistentFlags().StringVar(&source.Repository, "controller-repository", os.Getenv("GITHUB_REPOSITORY"),
		"Controller repository (default GITHUB_REPOSITORY)")
	command.PersistentFlags().StringVar(&source.Revision, "source-revision", os.Getenv("GITHUB_SHA"),
		"Source revision (default GITHUB_SHA)")
	command.PersistentFlags().StringVar(&source.Tag, "tag", "", "Stable release tag")
	command.AddCommand(newVerifyReleaseCommand(&source), newRecordImageCommand(&source), newAssembleReleaseCommand(&source),
		newBindTagCommand(&source), newVerifyPublicationCommand(&source))

	return command
}

func newVerifyReleaseCommand(source *release.Source) *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Check exact push CI and release tag availability with GH_TOKEN",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := releaseClient()
			if err != nil {
				return err
			}

			if err := source.Verify(cmd.Context(), client); err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(os.Getenv("GITHUB_OUTPUT"), map[string]string{"tag": source.Tag})
		},
	}
}

func newRecordImageCommand(source *release.Source) *cobra.Command {
	var kind, metadata string

	command := &cobra.Command{
		Use:   "record-image",
		Short: "Read the dashboard or agent image digest from Buildx metadata",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			reference, err := release.ImageReference(source.Repository, kind, metadata)
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(os.Getenv("GITHUB_OUTPUT"), map[string]string{"reference": reference})
		},
	}
	command.Flags().StringVar(&kind, "image", "", "Image role (dashboard or agent)")
	command.Flags().StringVar(&metadata, "metadata", "", "Buildx metadata file")

	return command
}

func newAssembleReleaseCommand(source *release.Source) *cobra.Command {
	var directory, dashboardImage, agentImage string

	command := &cobra.Command{
		Use:   "assemble",
		Short: "Verify binaries and write the release manifest and notes",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return source.Assemble(directory, dashboardImage, agentImage)
		},
	}
	command.Flags().StringVar(&directory, "binary-dir", "release", "Directory containing release binaries and SHA256SUMS")
	command.Flags().StringVar(&dashboardImage, "dashboard-image", "", "Digest-qualified dashboard image reference")
	command.Flags().StringVar(&agentImage, "agent-image", "", "Digest-qualified agent image reference")

	return command
}

func newBindTagCommand(source *release.Source) *cobra.Command {
	var directory string

	command := &cobra.Command{
		Use:   "bind-tag",
		Short: "Bind the exact release tag or verify an existing release with GH_TOKEN",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := releaseClient()
			if err != nil {
				return err
			}

			publish, err := source.PreparePublication(cmd.Context(), client, directory)
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(os.Getenv("GITHUB_OUTPUT"), map[string]string{"publish": strconv.FormatBool(publish)})
		},
	}
	command.Flags().StringVar(&directory, "binary-dir", "release", "Directory containing the verified release artifacts")

	return command
}

func newVerifyPublicationCommand(source *release.Source) *cobra.Command {
	var directory string

	command := &cobra.Command{
		Use:   "verify-publication",
		Short: "Check the exact published tag and asset digests with GH_TOKEN",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := releaseClient()
			if err != nil {
				return err
			}

			return source.VerifyPublication(cmd.Context(), client, directory)
		},
	}
	command.Flags().StringVar(&directory, "binary-dir", "release", "Directory containing the verified release artifacts")

	return command
}

func releaseClient() (*github.Client, error) {
	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GH_TOKEN")})
	if err != nil {
		return nil, fmt.Errorf("initialise release client from GH_TOKEN: %w", err)
	}

	return client, nil
}
