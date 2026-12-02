package repair

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func writeRoundActivity(directory string, iteration int, result Result, runErr error) error {
	if directory == "" {
		return nil
	}

	message := "OpenCode did not return a usable structured result."
	if runErr == nil {
		message = fmt.Sprintf("Status: %s\nModel: %s\nInput tokens: %d\nOutput tokens: %d\nRunner seconds: %d\n%s",
			result.Status, result.Model, result.InputTokens, result.OutputTokens, result.RunnerSeconds, result.Summary)
	}

	name := fmt.Sprintf("round-%d-agent.log", iteration)

	return writePublicRepairLog(directory, name, message)
}

func writeRoundValidation(directory string, iteration int, results []validation.Result, validationErr error) error {
	// A validated candidate already includes its command logs in the verified bundle.
	if directory == "" || validationErr == nil {
		return nil
	}

	for index, result := range results {
		if err := writeValidatorLogs(directory, iteration, index+1, result); err != nil {
			return err
		}
	}

	return nil
}

func writeValidatorLogs(directory string, iteration, validator int, result validation.Result) error {
	name := fmt.Sprintf("round-%d-validator-%02d.log", iteration, validator)
	if err := writePublicRepairLog(directory, name, fmt.Sprintf("%s: %s\n%s", result.ValidatorID, result.Status, result.Diagnostic)); err != nil {
		return err
	}

	for index, command := range result.Commands {
		if command.LogPath == "" {
			continue
		}

		log, err := readBoundedLog(command.LogPath)
		if err != nil {
			return fmt.Errorf("read validator command evidence: %w", err)
		}

		name := fmt.Sprintf("round-%d-validator-%02d-command-%02d.log", iteration, validator, index+1)
		if err := writePublicRepairLog(directory, name, fmt.Sprintf("%s (exit %d)\n%s", command.Name, command.ExitCode, log)); err != nil {
			return err
		}
	}

	return nil
}

func writeRejectedPatch(directory string, iteration int, patch []byte) error {
	if directory == "" || len(patch) > operation.MaxSupplementalPatchBytes || !operation.PublicPatchSafe(patch) {
		return nil
	}

	name := fmt.Sprintf("round-%d-candidate.patch", iteration)

	return workerprocess.WriteFile(filepath.Join(directory, name), patch)
}

func writePublicRepairLog(directory, name, message string) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create repair evidence directory: %w", err)
	}

	return workerprocess.WriteFile(filepath.Join(directory, name), []byte(operation.Diagnostic(message)))
}
