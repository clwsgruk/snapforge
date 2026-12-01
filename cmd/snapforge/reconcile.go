package main

import (
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newReconcileCommand(dependencies workerDependencies) *cobra.Command {
	return newCoverageCommand(dependencies, true)
}

func newCoverageCommand(dependencies workerDependencies, legacy bool) *cobra.Command {
	var (
		manifestPath    string
		failurePath     string
		resultsPath     string
		scanID          string
		inventorySource string
		coverageOutput  string
		envelopeOutput  string
		routesOutput    string
		requestID       string
		workDir         string
		githubOutput    string
		actions         *actionsContext
	)

	resultsFlag, envelopeFlag := "results-dir", "output"
	if legacy {
		resultsFlag, envelopeFlag = "results", "envelope-output"
	}

	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Compare batch results with the manifest and record coverage",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			scanID := scanID
			if !command.Flags().Changed("scan-id") {
				scanID = fmt.Sprintf("scan-%d", run.ID)
			}

			manifestPath := scanWorkPath(command, workDir, "manifest", manifestPath, "discovery/manifest.json")
			failurePath := scanWorkPath(command, workDir, "discovery-failure", failurePath, "discovery/discovery-failure.json")
			resultsPath := scanWorkPath(command, workDir, resultsFlag, resultsPath, "results")
			envelopeOutput := scanWorkPath(command, workDir, envelopeFlag, envelopeOutput, "reconcile/envelope.json")
			coverageOutput := scanWorkPath(command, workDir, "coverage-output", coverageOutput, "reconcile/coverage.json")
			routesOutput := scanWorkPath(command, workDir, "routes-output", routesOutput, "reconcile/routes.json")
			manifest := readReconcileManifest(manifestPath)
			failure := readReconcileFailure(failurePath)

			results, err := collection.LoadBatchArtifacts(resultsPath)
			if err != nil {
				results = nil // Lost or unreadable results become missing coverage, never success.
			}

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

			if err := writeWorkerFile(routesOutput, routes); err != nil {
				return err
			}

			if legacy {
				return nil
			}

			return appendGitHubOutputs(githubOutputPath(command, githubOutput), map[string]string{"event-id": envelope.EventID})
		},
	}

	command.Flags().StringVar(&manifestPath, "manifest", "manifest.json", "Original manifest, if discovery succeeded")
	command.Flags().StringVar(&failurePath, "discovery-failure", "discovery-failure.json", "Discovery failure artifact")
	command.Flags().StringVar(&resultsPath, resultsFlag, "results", "Directory tree of normalized batch results")
	command.Flags().StringVar(&scanID, "scan-id", "", "Stable scan identity (defaults to scan-<run-id>)")
	command.Flags().StringVar(&inventorySource, "inventory-source", defaultInventorySource(), "Default-branch Tokenator URL")
	command.Flags().StringVar(&coverageOutput, "coverage-output", "coverage.json", "Small scan coverage output")
	command.Flags().StringVar(&envelopeOutput, envelopeFlag, "envelope.json", "Terminal scan coverage envelope")
	command.Flags().StringVar(&routesOutput, "routes-output", "routes.json", "Recoverable due-work routing output")
	command.Flags().StringVar(&requestID, "request-id", "", "Stable dashboard scan request identity")
	actions = bindRunFlags(command, "monitor.yml", "", 1)

	if !legacy {
		command.Flags().StringVar(&workDir, "work-dir", "", "Job directory for default artifact paths")
		command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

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
