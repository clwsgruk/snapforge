package main

import (
	"fmt"
	"os"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newScanCommand(dependencies workerDependencies) *cobra.Command {
	var (
		manifestPath  string
		batchID       string
		outputPath    string
		inputPath     string
		detailInput   string
		detailOutput  string
		stepOutcome   string
		runAttempt    int
		runID         int64
		jobID         int64
		runRepository string
		requestID     string
		workflow      string
		normalize     bool
		options       collection.Options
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

			run := operation.Run{Repository: runRepository, Workflow: workflow, ID: runID, Attempt: runAttempt, JobID: jobID}

			if normalize {
				envelopeInput, err := readOptionalWorkerFile(inputPath, operation.MaxEnvelopeBytes)
				if err != nil {
					envelopeInput = nil
				}

				detailInputData, err := readOptionalWorkerFile(detailInput, collection.MaxBatchBytes)
				if err != nil {
					detailInputData = nil
				}

				envelope, detail, err := collection.NormalizeBatchEnvelope(manifest, batchID, run, requestID, envelopeInput, detailInputData,
					operation.StepOutcome(stepOutcome), nonNilNow(dependencies.now)())
				if err != nil {
					return err
				}

				encoded, err := collection.EncodeEnvelope(envelope)
				if err != nil {
					return err
				}

				if err := writeWorkerFile(outputPath, encoded); err != nil {
					return err
				}

				if detail == nil {
					return removeWorkerFile(detailOutput)
				}

				return writeWorkerFile(detailOutput, detail)
			}

			var usage scanUsage
			defer usage.report(command.ErrOrStderr())

			client, err := dependencies.withTransport(&usage).client()
			if err != nil {
				return err
			}

			service := collection.New(client, nil)

			result, err := service.CollectBatch(command.Context(), manifest, batchID, runAttempt, options, triage.New(triage.Registry(), nil))
			if err != nil {
				return fmt.Errorf("collect scan batch: %w", err)
			}

			prepared, err := collection.BuildBatchEnvelopeWithClassification(result, run, nonNilNow(dependencies.now)(),
				repairAgentDigest.MatchString(os.Getenv("SNAPFORGE_REPAIR_AGENT_DIGEST")))
			if err != nil {
				return err
			}

			prepared.Envelope.RequestID = requestID

			encoded, err := collection.EncodeEnvelope(prepared.Envelope)
			if err != nil {
				return err
			}

			if err := writeWorkerFile(outputPath, encoded); err != nil {
				return err
			}

			return writeWorkerFile(detailOutput, prepared.Detail)
		},
	}

	command.Flags().StringVar(&manifestPath, "manifest", "manifest.json", "Original immutable manifest artifact")
	command.Flags().StringVar(&batchID, "batch-id", "", "Manifest batch identity")
	command.Flags().StringVar(&outputPath, "output", "envelope.json", "Normalized per-batch envelope path")
	command.Flags().StringVar(&inputPath, "input", "envelope-raw.json", "Unnormalized worker envelope path")
	command.Flags().StringVar(&detailInput, "detail-input", "batch-detail-raw.json", "Unnormalized redacted detail path")
	command.Flags().StringVar(&detailOutput, "detail-output", "batch-detail.json", "Digest-bound redacted detail path")
	command.Flags().StringVar(&stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Batch workflow run attempt")
	command.Flags().Int64Var(&runID, "run-id", 0, "Monitor workflow run ID")
	command.Flags().Int64Var(&jobID, "job-id", 0, "Actions job ID, when known")
	command.Flags().StringVar(&runRepository, "run-repository", os.Getenv("GITHUB_REPOSITORY"), "Monitor controller repository")
	command.Flags().StringVar(&requestID, "request-id", "", "Stable dashboard scan request identity")
	command.Flags().StringVar(&workflow, "workflow", "monitor.yml", "Monitor workflow file name")
	command.Flags().BoolVar(&normalize, "normalize", false, "Normalize worker output without GitHub access")
	command.Flags().IntVar(&options.FailedLogLines, "failed-log-lines", 80, "Initial failed-job log excerpt line budget")
	command.Flags().IntVar(&options.FailedAnnotationLimit, "failed-annotation-limit", 20, "Failed-job annotation budget")
	command.Flags().IntVar(&options.RunsPerRepository, "runs-per-repository", 20, "Overall workflow runs per repository")
	command.Flags().IntVar(&options.WorkflowRunsPerWorkflow, "workflow-runs-per-workflow", 10, "Runs fetched per known workflow")
	requireFlags(command, "batch-id", "run-id")

	return command
}
