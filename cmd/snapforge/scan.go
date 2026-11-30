package main

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/spf13/cobra"
)

func newScanCommand(dependencies workerDependencies) *cobra.Command {
	var (
		manifestPath string
		batchID      string
		outputPath   string
		inputPath    string
		stepOutcome  string
		runAttempt   int
		normalize    bool
		options      collection.Options
	)

	command := &cobra.Command{
		Use:   "scan",
		Short: "Collect observations for one inventory batch",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			data, err := readWorkerFile(manifestPath, collection.MaxManifestBytes)
			if err != nil {
				return fmt.Errorf("read scan manifest: %w", err)
			}

			manifest, err := collection.DecodeManifest(data)
			if err != nil {
				return err
			}

			if normalize {
				input, err := readOptionalWorkerFile(inputPath, collection.MaxBatchBytes)
				if err != nil {
					input = nil // Invalid or unreadable worker output is normalized as worker-error.
				}

				result, err := collection.NormalizeBatchResult(manifest, batchID, runAttempt, input, stepOutcome, nonNilNow(dependencies.now)())
				if err != nil {
					return err
				}

				encoded, err := result.Encode()
				if err != nil {
					return err
				}

				return writeWorkerFile(outputPath, encoded)
			}

			client, err := dependencies.client()
			if err != nil {
				return err
			}

			service := collection.New(client, nil)

			result, err := service.CollectBatch(command.Context(), manifest, batchID, runAttempt, options, triage.New(triage.Registry(), nil))
			if err != nil {
				return fmt.Errorf("collect scan batch: %w", err)
			}

			encoded, err := result.Encode()
			if err != nil {
				return err
			}

			return writeWorkerFile(outputPath, encoded)
		},
	}

	command.Flags().StringVar(&manifestPath, "manifest", "manifest.json", "Original immutable manifest artifact")
	command.Flags().StringVar(&batchID, "batch-id", "", "Manifest batch identity")
	command.Flags().StringVar(&outputPath, "output", "batch.json", "Normalized per-batch result path")
	command.Flags().StringVar(&inputPath, "input", "batch.json", "Unnormalized worker result path")
	command.Flags().StringVar(&stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Original batch workflow run attempt")
	command.Flags().BoolVar(&normalize, "normalize", false, "Normalize worker output without GitHub access")
	command.Flags().IntVar(&options.FailedLogLines, "failed-log-lines", 80, "Initial failed-job log excerpt line budget")
	command.Flags().IntVar(&options.FailedAnnotationLimit, "failed-annotation-limit", 20, "Failed-job annotation budget")
	command.Flags().IntVar(&options.RunsPerRepository, "runs-per-repository", 20, "Overall workflow runs per repository")
	command.Flags().IntVar(&options.WorkflowRunsPerWorkflow, "workflow-runs-per-workflow", 10, "Runs fetched per known workflow")
	requireFlags(command, "batch-id")

	return command
}
