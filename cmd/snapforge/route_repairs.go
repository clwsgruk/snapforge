package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/spf13/cobra"
)

var (
	repairAgentDigest   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	errRouteAgentDigest = errors.New("SNAPFORGE_REPAIR_AGENT_DIGEST must be a SHA-256 image digest")
	errRouteSnapshot    = errors.New("repair routing requires a trusted and current data snapshot")
	errRouteController  = errors.New("repair routing requires a controller repository")
)

func newRouteRepairsCommand() *cobra.Command {
	var repository string

	command := &cobra.Command{
		Use: "route-repairs", Short: "Dispatch automatic repairs reserved on the data branch", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runRouteRepairs(cmd, repository)
		},
	}
	command.Flags().StringVar(&repository, "repository", os.Getenv("GITHUB_REPOSITORY"), "Controller repository")

	return command
}

func runRouteRepairs(cmd *cobra.Command, repository string) error {
	if !operation.ValidRepository(repository) {
		return errRouteController
	}

	digest := os.Getenv("SNAPFORGE_REPAIR_AGENT_DIGEST")
	if digest == "" {
		return nil
	}

	if !repairAgentDigest.MatchString(digest) {
		return errRouteAgentDigest
	}

	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
	if err != nil {
		return fmt.Errorf("initialize repair routing client: %w", err)
	}

	source := branch.NewSource(branch.ClientProviderFunc(func(context.Context) (branch.Client, error) {
		return client, nil
	}), branch.SourceOptions{Repository: repository, StateRef: "refs/heads/data", SnapshotPath: "dashboard.json"})

	view, err := source.Current(cmd.Context())
	if err != nil {
		return fmt.Errorf("read repair reservations: %w", err)
	}

	if !view.Trusted || view.Stale {
		return errRouteSnapshot
	}

	dashboard := snapshot.Dashboard{
		LastScan: view.LastScan, Coverage: view.Coverage, Findings: view.Findings,
		Classifications: view.ClassificationHistory,
	}
	for _, item := range view.Operations {
		dashboard.Operations = append(dashboard.Operations, item.Operation)
	}

	count, err := remediation.RouteAutomaticRepairs(cmd.Context(), client, repository, dashboard)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d automatic repair(s)\n", count)

	return err
}
