package remediation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errInvalidRepairLoopRequest = errors.New("invalid repair loop request")
	repairRequestIdentifier     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	repairRequestRepository     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	repairRequestGitSHA         = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func validateRepairRequest(request RepairRequest) error {
	switch {
	case !repairRequestIdentifier.MatchString(request.OperationID):
		return fmt.Errorf("%w: operation ID is invalid", errInvalidRepairLoopRequest)
	case request.Run.Workflow != "repair.yml" || request.Run.ID <= 0 || request.Run.Attempt <= 0 ||
		!repairRequestRepository.MatchString(request.Run.Repository):
		return fmt.Errorf("%w: run binding is invalid", errInvalidRepairLoopRequest)
	case request.StartingIteration < 0 || request.StartingIteration >= operation.MaxRepairIterations:
		return fmt.Errorf("%w: starting iteration is outside the remaining budget", errInvalidRepairLoopRequest)
	case (request.StartingIteration > 0) != (request.InitialPatchPath != ""):
		return fmt.Errorf("%w: only a revision needs a verified preceding patch", errInvalidRepairLoopRequest)
	case !repairRequestIdentifier.MatchString(request.Finding.ID) || !repairRequestRepository.MatchString(request.Finding.Repository):
		return fmt.Errorf("%w: finding identity is invalid", errInvalidRepairLoopRequest)
	case request.Classification.FindingID != "" && request.Classification.FindingID != request.Finding.ID:
		return fmt.Errorf("%w: classification does not match the finding", errInvalidRepairLoopRequest)
	case !repairRequestGitSHA.MatchString(request.BaseSHA):
		return fmt.Errorf("%w: base SHA must be a lowercase Git commit ID", errInvalidRepairLoopRequest)
	case request.FailedHeadSHA != "" && !repairRequestGitSHA.MatchString(request.FailedHeadSHA):
		return fmt.Errorf("%w: failed head SHA must be a lowercase Git commit ID", errInvalidRepairLoopRequest)
	case request.WorkspaceRoot == "" || request.OutputRoot == "" || request.CandidatePath == "" || request.StatsPath == "":
		return fmt.Errorf("%w: workspace, output, candidate and statistics paths are required", errInvalidRepairLoopRequest)
	case request.CandidatePath == request.StatsPath:
		return fmt.Errorf("%w: candidate and statistics paths must differ", errInvalidRepairLoopRequest)
	case request.Deadline.IsZero():
		return fmt.Errorf("%w: deadline is required", errInvalidRepairLoopRequest)
	}

	return nil
}

func removeStaleCandidate(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale repair candidate: %w", err)
	}

	return nil
}

func deadlineExceeded(ctx context.Context, deadline time.Time) bool {
	return errors.Is(ctx.Err(), context.DeadlineExceeded) || !time.Now().Before(deadline)
}

func isValidationRejection(err error) bool {
	return validation.IsRejected(err)
}

func isValidationUnavailable(err error, results []validation.Result) bool {
	if validation.IsUnavailable(err) {
		return true
	}

	for _, result := range results {
		if result.Status == "unavailable" {
			return true
		}
	}

	return false
}

func validationFeedback(results []validation.Result) []string {
	feedback := []string{}

	for _, result := range results {
		if result.Status == "passed" {
			continue
		}

		text := "validator " + result.ValidatorID + " rejected the previous complete patch"
		if result.Diagnostic != "" {
			text += ": " + result.Diagnostic
		}

		feedback = append(feedback, operation.Diagnostic(text))

		for _, command := range result.Commands {
			log, err := readBoundedLog(command.LogPath)
			if err != nil {
				// Structured validator diagnostics remain sufficient feedback when
				// a best-effort log excerpt is unavailable.
				continue
			}

			if log != "" {
				feedback = append(feedback, operation.Diagnostic(command.Name+" output:\n"+log))
			}
		}
	}

	return feedback
}

func readBoundedLog(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}

	data, readErr := io.ReadAll(io.LimitReader(file, 1<<20))

	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return "", err
	}

	return operation.Diagnostic(string(data)), nil
}

func validationFailureReason(results []validation.Result) string {
	if len(results) == 0 {
		return "validation failed without a validator result"
	}

	result := results[len(results)-1]

	reason := "validation failed: " + result.ValidatorID
	if result.Diagnostic != "" {
		reason += ": " + result.Diagnostic
	}

	return operation.Diagnostic(reason)
}

// ValidatorStats converts validator output to public evidence without host log
// paths, raw command text or prices.
func ValidatorStats(results []validation.Result) []RepairValidatorStats {
	stats := make([]RepairValidatorStats, 0, len(results))

	for _, result := range results {
		validator := RepairValidatorStats{
			ValidatorID: operation.Diagnostic(result.ValidatorID), Status: operation.Diagnostic(result.Status),
			Diagnostic: operation.Diagnostic(result.Diagnostic), Architecture: operation.Diagnostic(result.Architecture),
			Commands: make([]RepairCommandStats, 0, len(result.Commands)), UnvalidatedArchitectures: []string{},
		}
		for _, command := range result.Commands {
			validator.Commands = append(validator.Commands, RepairCommandStats{
				Name: operation.Diagnostic(command.Name), ExitCode: command.ExitCode, DurationMS: command.DurationMS,
			})
		}

		for _, architecture := range result.UnvalidatedArchitectures {
			validator.UnvalidatedArchitectures = append(validator.UnvalidatedArchitectures, operation.Diagnostic(architecture))
		}

		stats = append(stats, validator)
	}

	return stats
}

func writeRepairStats(path string, stats RepairStats) error {
	data, err := json.MarshalIndent(stats, "", "  ")
	if err != nil {
		return err
	}

	data = append(data, '\n')

	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return err
	}

	file, err := os.CreateTemp(directory, ".repair-stats-*")
	if err != nil {
		return err
	}

	temporary := file.Name()
	defer func() { _ = os.Remove(temporary) }() // Rename removes it on success; cleanup is best effort otherwise.

	_, writeErr := file.Write(data)

	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}

	return os.Rename(temporary, path)
}
