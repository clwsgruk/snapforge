package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newScanCommand(dependencies workerDependencies) *cobra.Command {
	return newScanModeCommand(dependencies, "scan")
}

func newScanGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := &cobra.Command{
		Use:   "scan",
		Short: "Discover inventory, collect batches and reconcile coverage",
	}
	group.AddCommand(newDiscoverCommand(dependencies), newScanModeCommand(dependencies, "collect"),
		newScanModeCommand(dependencies, "normalize"), newCoverageCommand(dependencies, false))

	return keepLegacyGroup(group, newScanCommand(dependencies))
}

func newScanModeCommand(dependencies workerDependencies, name string) *cobra.Command {
	var (
		manifestPath string
		batchID      string
		outputPath   string
		inputPath    string
		detailInput  string
		detailOutput string
		stepOutcome  string
		requestID    string
		workDir      string
		githubOutput string
		options      scan.Options
		actions      *actionsContext
	)

	legacy := name == "scan"
	normalize := name == "normalize"

	summary := "Collect observations for one inventory batch"
	if normalize {
		summary = "Normalize one batch result against its manifest and run identity"
	}

	command := &cobra.Command{
		Use:   name,
		Short: summary,
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			manifestPath := scanWorkPath(command, workDir, "manifest", manifestPath, "discovery/manifest.json")

			data, err := workerprocess.ReadFile(manifestPath, scan.MaxManifestBytes)
			if err != nil {
				return fmt.Errorf("read scan manifest: %w", err)
			}

			manifest, err := scan.DecodeManifest(data)
			if err != nil {
				return err
			}

			if normalize {
				inputPath := scanWorkPath(command, workDir, "input", inputPath, "envelope-raw.json")
				detailInput := scanWorkPath(command, workDir, "detail-input", detailInput, "batch-detail-raw.json")
				outputPath := scanWorkPath(command, workDir, "output", outputPath, "envelope.json")
				detailOutput := scanWorkPath(command, workDir, "detail-output", detailOutput, "batch-detail.json")

				envelopeInput, err := workerprocess.ReadOptionalFile(inputPath, operation.MaxEnvelopeBytes)
				if err != nil {
					envelopeInput = nil
				}

				detailInputData, err := workerprocess.ReadOptionalFile(detailInput, scan.MaxBatchBytes)
				if err != nil {
					detailInputData = nil
				}

				envelope, detail, err := scan.NormalizeBatchEnvelope(manifest, batchID, run, requestID, envelopeInput, detailInputData,
					operation.StepOutcome(stepOutcome), nonNilNow(dependencies.now)())
				if err != nil {
					return err
				}

				encoded, err := scan.EncodeEnvelope(envelope)
				if err != nil {
					return err
				}

				if err := workerprocess.WriteFile(outputPath, encoded); err != nil {
					return err
				}

				if detail == nil {
					err = workerprocess.RemoveFile(detailOutput)
				} else {
					err = workerprocess.WriteFile(detailOutput, detail)
				}

				if err != nil {
					return err
				}

				if legacy {
					return nil
				}

				return workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput), map[string]string{"event-id": envelope.EventID})
			}

			outputPath := scanWorkPath(command, workDir, "output", outputPath, "envelope-raw.json")
			detailOutput := scanWorkPath(command, workDir, "detail-output", detailOutput, "batch-detail-raw.json")

			var usage scanUsage
			defer usage.report(command.ErrOrStderr())

			client, err := dependencies.withTransport(&usage).client()
			if err != nil {
				return err
			}

			service := scan.New(client)

			result, err := service.CollectBatch(command.Context(), manifest, batchID, run.Attempt, options, triage.New(triage.Registry(), nil))
			if err != nil {
				return fmt.Errorf("collect scan batch: %w", err)
			}

			prepared, err := scan.BuildBatchEnvelopeWithClassification(result, run, nonNilNow(dependencies.now)(),
				repairAgentDigest.MatchString(os.Getenv("SNAPFORGE_REPAIR_AGENT_DIGEST")))
			if err != nil {
				return err
			}

			prepared.Envelope.RequestID = requestID

			encoded, err := scan.EncodeEnvelope(prepared.Envelope)
			if err != nil {
				return err
			}

			if err := workerprocess.WriteFile(outputPath, encoded); err != nil {
				return err
			}

			return workerprocess.WriteFile(detailOutput, prepared.Detail)
		},
	}

	flags := command.Flags()
	flags.StringVar(&manifestPath, "manifest", "manifest.json", "Original immutable manifest artifact")
	flags.StringVar(&batchID, "batch-id", "", "Manifest batch identity")
	flags.StringVar(&requestID, "request-id", "", "Stable dashboard scan request identity")

	actions = bindRunFlags(command, "monitor.yml", "", 1)
	requireFlags(command, "batch-id")

	if legacy {
		flags.BoolVar(&normalize, "normalize", false, "Normalize worker output without GitHub access")
	} else {
		flags.StringVar(&workDir, "work-dir", "", "Job directory for default artifact paths")
	}

	outputDefault, detailDefault := "envelope.json", "batch-detail.json"
	if name == "collect" {
		outputDefault, detailDefault = "envelope-raw.json", "batch-detail-raw.json"
	}

	flags.StringVar(&outputPath, "output", outputDefault, "Per-batch envelope path")
	flags.StringVar(&detailOutput, "detail-output", detailDefault, "Digest-bound redacted detail path")

	if legacy || normalize {
		flags.StringVar(&inputPath, "input", "envelope-raw.json", "Unnormalized worker envelope path")
		flags.StringVar(&detailInput, "detail-input", "batch-detail-raw.json", "Unnormalized redacted detail path")
		flags.StringVar(&stepOutcome, "step-outcome", "", "Actions worker step outcome for normalization")
	}

	if !legacy && normalize {
		flags.StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	}

	if legacy || !normalize {
		flags.IntVar(&options.FailedLogLines, "failed-log-lines", 80, "Initial failed-job log excerpt line budget")
		flags.IntVar(&options.FailedAnnotationLimit, "failed-annotation-limit", 20, "Failed-job annotation budget")
		flags.IntVar(&options.RunsPerRepository, "runs-per-repository", 20, "Overall workflow runs per repository")
		flags.IntVar(&options.WorkflowRunsPerWorkflow, "workflow-runs-per-workflow", 10, "Runs fetched per known workflow")
	}

	return command
}

func scanWorkPath(command *cobra.Command, workDir, flag, explicitPath, relativePath string) string {
	if workDir == "" || command.Flags().Changed(flag) {
		return explicitPath
	}

	return filepath.Join(workDir, filepath.FromSlash(relativePath))
}
