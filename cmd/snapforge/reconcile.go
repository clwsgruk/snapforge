package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newReconcileCommand(dependencies workerDependencies) *cobra.Command {
	var (
		manifestPath    string
		failurePath     string
		resultsPath     string
		scanID          string
		inventorySource string
		coverageOutput  string
		envelopeOutput  string
		routesOutput    string
		runAttempt      int
		runID           int64
		jobID           int64
		runRepository   string
		requestID       string
		workflow        string
	)

	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Compare batch results with the manifest and route due work",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			manifest := readReconcileManifest(manifestPath)
			failure := readReconcileFailure(failurePath)

			results, err := collection.LoadBatchArtifacts(resultsPath)
			if err != nil {
				results = nil // Lost or unreadable results become missing coverage, never success.
			}

			run := operation.Run{Repository: runRepository, Workflow: workflow, ID: runID, Attempt: runAttempt, JobID: jobID}

			reconciliation, err := collection.Reconcile(collection.ReconcileRequest{
				ScanID:          scanID,
				InventorySource: inventorySource,
				Manifest:        manifest,
				Failure:         failure,
				Artifacts:       results,
				Run:             run,
				RequestID:       requestID,
			})

			occurredAt := nonNilNow(dependencies.now)()

			var envelope operation.Envelope
			if err == nil {
				envelope, err = collection.BuildCoverageEnvelope(reconciliation, run, occurredAt)
			}

			if err != nil {
				reconciliation = collection.Reconciliation{
					Coverage: collection.ScanCoverage{
						ScanID:               scanID,
						Inventory:            collection.InventorySource{URL: inventorySource},
						ExpectedRepositories: []string{},
						Batches:              []collection.CoverageBatch{},
					},
					Routes: collection.RouteFile{SchemaVersion: collection.RouteSchemaVersion, ScanID: scanID, Routes: []collection.WorkRoute{}},
				}
				envelope = operation.FailureRecord(operation.Expected{
					OperationID: "op-" + scanID,
					Kind:        operation.KindScan,
					Run:         run,
					StepOutcome: operation.StepFailure,
					OccurredAt:  occurredAt,
				}, err)
			}

			envelope.RequestID = requestID

			envelopeData, err := collection.EncodeEnvelope(envelope)
			if err != nil {
				return err
			}

			if err := writeWorkerFile(envelopeOutput, envelopeData); err != nil {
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
	command.Flags().StringVar(&envelopeOutput, "envelope-output", "envelope.json", "Terminal scan coverage envelope")
	command.Flags().StringVar(&routesOutput, "routes-output", "routes.json", "Recoverable due-work routing output")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Reconcile workflow run attempt")
	command.Flags().Int64Var(&runID, "run-id", 0, "Monitor workflow run ID")
	command.Flags().Int64Var(&jobID, "job-id", 0, "Actions job ID, when known")
	command.Flags().StringVar(&runRepository, "run-repository", os.Getenv("GITHUB_REPOSITORY"), "Monitor controller repository")
	command.Flags().StringVar(&requestID, "request-id", "", "Stable dashboard scan request identity")
	command.Flags().StringVar(&workflow, "workflow", "monitor.yml", "Monitor workflow file name")
	requireFlags(command, "scan-id", "run-id")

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
