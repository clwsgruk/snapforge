package validation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// ReportRunner produces evidence from a parity suite after its preflight check.
type ReportRunner interface {
	Preflight(context.Context, []string) error
	Validate(context.Context, Input) ([]Result, error)
}

// WriteParityReport runs validation and writes its typed report. Private guest
// evidence includes host-local log paths for ingestion by the VM transport.
func WriteParityReport(ctx context.Context, runner ReportRunner, input Input, outputPath string, bindCandidate, privateLogs bool) error {
	if bindCandidate || privateLogs {
		tree, err := validateTreeAndPatch(ctx, input)
		if err != nil {
			return err
		}

		input.TreeSHA = tree
	}

	report := Report{
		SchemaVersion: ReportSchemaVersion, BaseSHA: input.BaseSHA,
		TreeSHA: input.TreeSHA, PatchDigest: input.PatchDigest, Validators: []ValidatorStats{},
	}

	if err := runner.Preflight(ctx, input.RequiredValidators); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}

		report.Outcome = "validator-unavailable"

		return writeParityReport(outputPath, report)
	}

	results, validationErr := runner.Validate(ctx, input)
	if privateLogs {
		if _, err := validateTreeAndPatch(ctx, input); err != nil {
			return err
		}

		report.Evidence = results
	}

	report.Validators = PublicStats(results)

	outcome, err := validationOutcome(validationErr)
	if err != nil {
		return err
	}

	report.Outcome = outcome

	return writeParityReport(outputPath, report)
}

func validationOutcome(err error) (string, error) {
	switch {
	case err == nil:
		return "validated", nil
	case IsRejected(err):
		return "validation-failed", nil
	case IsUnavailable(err):
		return "validator-unavailable", nil
	default:
		return "", fmt.Errorf("run parity validation: %w", err)
	}
}

func writeParityReport(path string, report Report) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(path, append(data, '\n'))
}
