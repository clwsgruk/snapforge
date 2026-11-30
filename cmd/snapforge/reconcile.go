package main

import (
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/spf13/cobra"
)

func newReconcileCommand() *cobra.Command {
	var (
		manifestPath    string
		failurePath     string
		resultsPath     string
		scanID          string
		inventorySource string
		coverageOutput  string
		routesOutput    string
	)

	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Compare batch results with the manifest and route due work",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			manifest := readReconcileManifest(manifestPath)
			failure := readReconcileFailure(failurePath)

			results, err := collection.LoadBatchResults(resultsPath)
			if err != nil {
				results = nil // Lost or unreadable results become missing coverage, never success.
			}

			reconciliation, err := collection.Reconcile(collection.ReconcileRequest{
				ScanID:          scanID,
				InventorySource: inventorySource,
				Manifest:        manifest,
				Failure:         failure,
				Results:         results,
			})
			if err != nil {
				return err
			}

			coverage, err := json.MarshalIndent(reconciliation.Coverage, "", "  ")
			if err != nil {
				return fmt.Errorf("encode scan coverage: %w", err)
			}

			coverage = append(coverage, '\n')
			if err := writeWorkerFile(coverageOutput, coverage); err != nil {
				return err
			}

			routes, err := reconciliation.Routes.Encode()
			if err != nil {
				return err
			}

			return writeWorkerFile(routesOutput, routes)
		},
	}

	command.Flags().StringVar(&manifestPath, "manifest", "manifest.json", "Original manifest, if discovery succeeded")
	command.Flags().StringVar(&failurePath, "discovery-failure", "discovery-failure.json", "Discovery failure artifact")
	command.Flags().StringVar(&resultsPath, "results", "results", "Directory tree of normalized batch results")
	command.Flags().StringVar(&scanID, "scan-id", "", "Stable scan and operation identity")
	command.Flags().StringVar(&inventorySource, "inventory-source", defaultInventorySource(), "Default-branch Tokenator URL")
	command.Flags().StringVar(&coverageOutput, "coverage-output", "coverage.json", "Small scan coverage output")
	command.Flags().StringVar(&routesOutput, "routes-output", "routes.json", "Recoverable due-work routing output")
	requireFlags(command, "scan-id")

	return command
}

func readReconcileManifest(path string) *collection.Manifest {
	data, err := readOptionalWorkerFile(path, collection.MaxManifestBytes)
	if err != nil || len(data) == 0 {
		return nil
	}

	manifest, err := collection.DecodeManifest(data)
	if err != nil {
		return nil
	}

	return &manifest
}

func readReconcileFailure(path string) *collection.DiscoveryFailure {
	data, err := readOptionalWorkerFile(path, collection.MaxDiscoveryFailureBytes)
	if err != nil || len(data) == 0 {
		return nil
	}

	failure, err := collection.DecodeDiscoveryFailure(data)
	if err != nil {
		return nil
	}

	return &failure
}

func defaultInventorySource() string {
	return "https://github.com/" + collection.DefaultTokenatorRepository + "/blob/HEAD/" + collection.DefaultTokenatorPath
}
