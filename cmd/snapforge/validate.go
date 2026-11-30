package main

import (
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

type validationCommandReport struct {
	SchemaVersion string                             `json:"schema_version"`
	BaseSHA       string                             `json:"base_sha"`
	Outcome       string                             `json:"outcome"`
	Validators    []remediation.RepairValidatorStats `json:"validators"`
}

func newValidateCommand() *cobra.Command {
	var (
		workspace    string
		repository   string
		baseSHA      string
		outputDir    string
		outputPath   string
		workflowPath string
	)

	command := &cobra.Command{
		Use:   "validate",
		Short: "Run parity validators on an exact repair candidate",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			registry, err := newParityValidators()
			if err != nil {
				return err
			}

			report := validationCommandReport{
				SchemaVersion: "snapforge-validation-report-v1", BaseSHA: baseSHA,
				Validators: []remediation.RepairValidatorStats{},
			}

			preflightErr := registry.Preflight(command.Context(), operation.RequiredRepairValidators())
			if preflightErr != nil {
				report.Outcome = "validator-unavailable"

				return writeValidationCommandReport(outputPath, report)
			}

			results, validationErr := registry.Validate(command.Context(), validation.Input{
				ExecutionID: "validate", Repository: repository, Workspace: workspace, BaseSHA: baseSHA,
				OutputDir: outputDir, Architecture: "amd64", RequiredValidators: operation.RequiredRepairValidators(), WorkflowPath: workflowPath,
			})
			report.Validators = remediation.ValidatorStats(results)

			switch {
			case validationErr == nil:
				report.Outcome = "validated"
			case validation.IsRejected(validationErr):
				report.Outcome = "validation-failed"
			case validation.IsUnavailable(validationErr):
				report.Outcome = "validator-unavailable"
			default:
				return fmt.Errorf("run parity validation: %w", validationErr)
			}

			return writeValidationCommandReport(outputPath, report)
		},
	}

	command.Flags().StringVar(&workspace, "workspace", "", "Exact candidate checkout")
	command.Flags().StringVar(&repository, "repository", "", "Target owner/name")
	command.Flags().StringVar(&baseSHA, "base-sha", "", "Candidate base commit")
	command.Flags().StringVar(&outputDir, "output-dir", "validation-output", "Private validator logs and temporary snap")
	command.Flags().StringVar(&outputPath, "output", "validation-report.json", "Public redacted validation report")
	command.Flags().StringVar(&workflowPath, "workflow", "", "Original failed workflow path to retain")
	requireFlags(command, "workspace", "repository", "base-sha")

	return command
}

func writeValidationCommandReport(path string, report validationCommandReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}

	return writeWorkerFile(path, append(data, '\n'))
}
