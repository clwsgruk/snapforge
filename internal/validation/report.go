package validation

import (
	"encoding/json"
	"errors"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ReportSchemaVersion is the parity report wire version.
const ReportSchemaVersion = "snapforge-validation-report-v1"

// ErrInvalidGuestReport indicates that candidate or parity evidence did not match.
var ErrInvalidGuestReport = errors.New("isolated validation guest returned invalid evidence")

// Report records parity results and optional private guest evidence.
type Report struct {
	SchemaVersion string           `json:"schema_version"`
	BaseSHA       string           `json:"base_sha"`
	TreeSHA       string           `json:"tree_sha,omitempty"`
	PatchDigest   string           `json:"patch_digest,omitempty"`
	Outcome       string           `json:"outcome"`
	Validators    []ValidatorStats `json:"validators"`
	Evidence      []Result         `json:"evidence,omitempty"`
}

// ValidatorStats is the dashboard-safe subset of validator evidence.
// Detailed redacted logs are included only in a validated candidate bundle.
type ValidatorStats struct {
	ValidatorID              string         `json:"validator_id"`
	Status                   string         `json:"status"`
	Diagnostic               string         `json:"diagnostic,omitempty"`
	Architecture             string         `json:"architecture"`
	Commands                 []CommandStats `json:"commands"`
	UnvalidatedArchitectures []string       `json:"unvalidated_architectures"`
}

// CommandStats records command outcome without exposing a runner path.
type CommandStats struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
}

// PublicStats converts validator output to public evidence without host log
// paths, raw command text or prices.
func PublicStats(results []Result) []ValidatorStats {
	stats := make([]ValidatorStats, 0, len(results))

	for _, result := range results {
		validator := ValidatorStats{
			ValidatorID: operation.Diagnostic(result.ValidatorID), Status: operation.Diagnostic(result.Status),
			Diagnostic: operation.Diagnostic(result.Diagnostic), Architecture: operation.Diagnostic(result.Architecture),
			Commands: make([]CommandStats, 0, len(result.Commands)), UnvalidatedArchitectures: []string{},
		}
		for _, command := range result.Commands {
			validator.Commands = append(validator.Commands, CommandStats{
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

// DecodeGuestReport verifies evidence belongs to the exact candidate and parity suite.
func DecodeGuestReport(data []byte, input Input) (Report, error) {
	var report Report
	if err := json.Unmarshal(data, &report); err != nil || report.SchemaVersion != ReportSchemaVersion ||
		report.BaseSHA != input.BaseSHA || report.TreeSHA != input.TreeSHA || report.PatchDigest != input.PatchDigest {
		return Report{}, ErrInvalidGuestReport
	}

	required := operation.RequiredRepairValidators()
	if len(report.Evidence) > len(required) || report.Outcome == "validated" && len(report.Evidence) != len(required) {
		return Report{}, ErrInvalidGuestReport
	}

	for index, result := range report.Evidence {
		if result.ValidatorID != required[index] || len(result.Commands) > 64 || report.Outcome == "validated" && result.Status != "passed" {
			return Report{}, ErrInvalidGuestReport
		}
	}

	return report, nil
}
