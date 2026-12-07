package repair

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func writeRoundActivity(directory string, iteration int, result Result, runErr error) error {
	if directory == "" {
		return nil
	}

	message := "OpenCode did not return a usable structured result."
	if diagnostic := agent.ResultDiagnostic(runErr); diagnostic != "" {
		message = diagnostic
	}

	if runErr == nil {
		message = fmt.Sprintf("Status: %s\nModel: %s\nInput tokens: %d\nOutput tokens: %d\nRunner seconds: %d\n%s",
			result.Status, result.Model, result.InputTokens, result.OutputTokens, result.RunnerSeconds, result.Summary)
	}

	name := fmt.Sprintf("round-%d-agent.log", iteration)

	return writePublicRepairLog(directory, name, message)
}

func writeRoundValidation(directory string, iteration int, results []validation.Result, retain bool) error {
	// A validated candidate already includes its command logs in the verified bundle.
	if directory == "" || !retain {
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

// Publishing an unvalidated patch grants no staging authority. Bind even a
// time-limited round to the exact host-derived bytes when they are public-safe.
func (r *repairIteration) retainUnvalidatedPatch(directory, path string) error {
	if r.attempt.Status != "rejected" && r.outcome != operation.OutcomeValidatorUnavailable && r.outcome != operation.OutcomeTimeBudgetExhausted {
		return nil
	}

	patch, err := workerprocess.ReadFile(path, operation.MaxSupplementalPatchBytes)
	if err != nil {
		info, statErr := os.Stat(path)
		if statErr == nil && info.Size() > operation.MaxSupplementalPatchBytes {
			return nil
		}

		return err
	}

	if !operation.PublicPatchSafe(patch) {
		return nil
	}

	digest := operation.PayloadDigest(patch)
	if r.attempt.PatchDigest != "" && r.attempt.PatchDigest != digest {
		return errInvalidCandidatePatch
	}

	r.attempt.PatchDigest = digest
	name := fmt.Sprintf("round-%d-candidate.patch", r.attempt.Iteration)

	return workerprocess.WriteFile(filepath.Join(directory, name), patch)
}

func writePublicRepairLog(directory, name, message string) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create repair evidence directory: %w", err)
	}

	return workerprocess.WriteFile(filepath.Join(directory, name), []byte(operation.Diagnostic(message)))
}
