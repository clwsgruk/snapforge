package main

import (
	"errors"
	"os"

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
