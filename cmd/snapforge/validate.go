package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/validation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newValidateCommand() *cobra.Command {
	return newCandidateValidationCommand("repository")
}

func newRepairValidateCommand() *cobra.Command {
	return newCandidateValidationCommand("target-repository")
}

func newCandidateValidationCommand(repositoryFlag string) *cobra.Command {
	var (
		workspace    string
		repository   string
		baseSHA      string
		outputDir    string
		outputPath   string
		workflowPath string
		privateLogs  bool
		vmTemplate   string
		treeSHA      string
		patchDigest  string
		patchPath    string
	)

	command := &cobra.Command{
		Use:   "validate",
		Short: "Run parity validators on an exact repair candidate",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			var (
				registry repair.Validators
				err      error
			)
			if vmTemplate == "" {
				registry, err = newParityValidators()
			} else {
				registry = lxdParityRunner{template: vmTemplate}
			}

			if err != nil {
				return err
			}

			input := validation.Input{
				ExecutionID: "validate", Repository: repository, Workspace: workspace, BaseSHA: baseSHA,
				TreeSHA: treeSHA, PatchDigest: patchDigest, PatchPath: patchPath,
				OutputDir: outputDir, Architecture: "amd64", RequiredValidators: operation.RequiredRepairValidators(), WorkflowPath: workflowPath,
			}
			if privateLogs || vmTemplate != "" {
				actual, err := validateTreeAndPatch(command.Context(), input)
				if err != nil {
					return err
				}

				input.TreeSHA = actual
			}

			report := validation.Report{
				SchemaVersion: validation.ReportSchemaVersion, BaseSHA: baseSHA,
				TreeSHA: input.TreeSHA, PatchDigest: input.PatchDigest,
				Validators: []validation.ValidatorStats{},
			}

			preflightErr := registry.Preflight(command.Context(), operation.RequiredRepairValidators())
			if preflightErr != nil {
				report.Outcome = "validator-unavailable"

				return writeValidationCommandReport(outputPath, report)
			}

			results, validationErr := registry.Validate(command.Context(), input)
			if privateLogs {
				if _, err := validateTreeAndPatch(command.Context(), input); err != nil {
					return err
				}
			}

			report.Validators = validation.PublicStats(results)
			if privateLogs {
				report.Evidence = results
			}

			report.Outcome, err = validationCommandOutcome(validationErr)
			if err != nil {
				return err
			}

			return writeValidationCommandReport(outputPath, report)
		},
	}

	command.Flags().StringVar(&workspace, "workspace", "", "Exact candidate checkout")
	command.Flags().StringVar(&repository, repositoryFlag, "", "Target owner/name")
	command.Flags().StringVar(&baseSHA, "base-sha", "", "Candidate base commit")
	command.Flags().StringVar(&outputDir, "output-dir", "validation-output", "Private validator logs and temporary snap")
	command.Flags().StringVar(&outputPath, "output", "validation-report.json", "Public redacted validation report")
	command.Flags().StringVar(&workflowPath, "workflow", "", "Original failed workflow path to retain")
	command.Flags().BoolVar(&privateLogs, "private-guest-evidence", false, "Include private command evidence paths for the validation VM transport")
	command.Flags().StringVar(&vmTemplate, "validation-vm-template", "", "Stopped trusted LXD VM template for isolated validation")
	command.Flags().StringVar(&treeSHA, "tree-sha", "", "Expected candidate Git tree for guest validation")
	command.Flags().StringVar(&patchDigest, "patch-digest", "", "Expected complete candidate patch digest")
	command.Flags().StringVar(&patchPath, "patch", "", "Complete candidate patch used in the isolated guest")
	command.MarkFlagsMutuallyExclusive("private-guest-evidence", "validation-vm-template")
	requireFlags(command, "workspace", repositoryFlag, "base-sha")

	return command
}

func validationCommandOutcome(err error) (string, error) {
	switch {
	case err == nil:
		return "validated", nil
	case validation.IsRejected(err):
		return "validation-failed", nil
	case validation.IsUnavailable(err), errors.Is(err, errValidationGuest):
		return "validator-unavailable", nil
	default:
		return "", fmt.Errorf("run parity validation: %w", err)
	}
}

func writeValidationCommandReport(path string, report validation.Report) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(path, append(data, '\n'))
}
