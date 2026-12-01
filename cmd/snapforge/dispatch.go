package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/spf13/cobra"
)

var (
	errDispatchKind       = errors.New("--kind must be repair, classification or automatic-effect")
	errDispatchScope      = errors.New("--classification-operation-id requires --kind automatic-effect")
	errDispatchController = errors.New("--controller-repository is available for repair and classification dispatch")
)

func newDispatchCommand(dependencies workerDependencies) *cobra.Command {
	var kind, controller, classificationID string

	command := &cobra.Command{
		Use:   "dispatch",
		Short: "Dispatch published reservations of one kind",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if kind != "automatic-effect" && cmd.Flags().Changed("classification-operation-id") {
				return errDispatchScope
			}

			switch kind {
			case "repair":
				return runRouteRepairs(cmd, controller)
			case "classification":
				return runRouteClassifications(cmd, controller)
			case "automatic-effect":
				if cmd.Flags().Changed("controller-repository") {
					return errDispatchController
				}

				return runRouteAutomaticEffects(cmd, dependencies, classificationID)
			default:
				return errDispatchKind
			}
		},
	}
	command.Flags().StringVar(&kind, "kind", "", "Reservation kind (repair, classification, automatic-effect)")
	command.Flags().StringVar(&controller, "controller-repository", os.Getenv("GITHUB_REPOSITORY"), "Controller repository for repair or classification dispatch")
	command.Flags().StringVar(&classificationID, "classification-operation-id", "", "Limit automatic-effect dispatch to this published classifier result")
	requireFlags(command, "kind")

	return command
}

const repairAgentDigestSetting = "SNAPFORGE_REPAIR_AGENT_DIGEST"

var (
	repairAgentDigest   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	errRouteAgentDigest = errors.New(repairAgentDigestSetting + " must use sha256: followed by 64 lowercase hexadecimal digits")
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

func dispatchAgentEnabled(cmd *cobra.Command) (bool, error) {
	digest := os.Getenv(repairAgentDigestSetting)
	if digest == "" {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Skipping dispatch because "+repairAgentDigestSetting+" is unset or empty") // Skip messages are best effort.

		return false, nil
	}

	if !repairAgentDigest.MatchString(digest) {
		return false, errRouteAgentDigest
	}

	return true, nil
}

func runRouteRepairs(cmd *cobra.Command, repository string) error {
	enabled, err := dispatchAgentEnabled(cmd)
	if err != nil || !enabled {
		return err
	}

	if !operation.ValidRepository(repository) {
		return errRouteController
	}

	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
	if err != nil {
		return fmt.Errorf("initialize repair routing client: %w", err)
	}

	reader := databranch.Reader{Repository: repository}

	revision, err := reader.Current(cmd.Context(), client)
	if err != nil {
		return fmt.Errorf("read repair reservations: %w", err)
	}

	if !revision.Trusted {
		return errRouteSnapshot
	}

	count, err := repair.RouteAutomaticRepairs(cmd.Context(), client, repository, revision.Dashboard)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d automatic repair(s)\n", count)

	return err
}

func newRouteClassificationsCommand() *cobra.Command {
	var controller string

	cmd := &cobra.Command{
		Use: "route-classifications", Short: "Dispatch published classification reservations", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runRouteClassifications(cmd, controller)
		},
	}
	cmd.Flags().StringVar(&controller, "controller", os.Getenv("GITHUB_REPOSITORY"), "Controller repository")

	return cmd
}

func runRouteClassifications(cmd *cobra.Command, controller string) error {
	enabled, err := dispatchAgentEnabled(cmd)
	if err != nil || !enabled {
		return err
	}

	client, dashboard, err := classificationDashboard(cmd.Context(), controller)
	if err != nil {
		return err
	}

	count, err := scan.DispatchClassifications(cmd.Context(), client, controller, dashboard)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d classification reservation(s)\n", count)

	return err
}

func classificationDashboard(ctx context.Context, controller string) (*github.Client, snapshot.Dashboard, error) {
	if !operation.ValidRepository(controller) {
		return nil, snapshot.Dashboard{}, scan.ErrClassificationDispatch
	}

	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
	if err != nil {
		return nil, snapshot.Dashboard{}, scan.ErrClassificationState
	}

	dashboard, err := scan.ClassificationDashboard(ctx, client, controller)
	if err != nil {
		return nil, snapshot.Dashboard{}, err
	}

	return client, dashboard, nil
}
