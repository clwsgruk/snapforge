// Package validation builds and tests proposed repository changes.
package validation

import (
	"context"
	"errors"
)

// Input identifies an immutable checkout and native build target.
type Input struct {
	ExecutionID  string
	Repository   string
	Workspace    string
	BaseSHA      string
	OutputDir    string
	Architecture string
}

// CommandResult records one validation command without embedding its full logs.
type CommandResult struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	LogPath    string `json:"log_path"`
}

// Result is the structured evidence bound to a change proposal.
type Result struct {
	ValidatorID              string          `json:"validator_id"`
	Status                   string          `json:"status"`
	Architecture             string          `json:"architecture"`
	Commands                 []CommandResult `json:"commands"`
	SnapPaths                []string        `json:"snap_paths"`
	UnvalidatedArchitectures []string        `json:"unvalidated_architectures"`
}

// Validator performs one isolated validation strategy or reports that it is unavailable.
type Validator interface {
	ID() string
	Validate(context.Context, Input) (Result, error)
}

// Registry is an explicit ordered set of required validators.
type Registry struct {
	validators []Validator
}

// NewRegistry returns a registry that requires every configured validator to pass.
func NewRegistry(validators ...Validator) (*Registry, error) {
	if len(validators) == 0 {
		return nil, errors.New("at least one validator is required")
	}
	return &Registry{validators: validators}, nil
}

// Validate runs required validators in order, stopping on unavailable or failed evidence.
func (r *Registry) Validate(ctx context.Context, input Input) ([]Result, error) {
	if input.Repository == "" || input.Workspace == "" || input.BaseSHA == "" {
		return nil, errors.New("validation requires one repository, workspace, and base SHA")
	}
	results := []Result{}
	for _, validator := range r.validators {
		result, err := validator.Validate(ctx, input)
		results = append(results, result)
		if err != nil {
			return results, err
		}
		if result.Status != "passed" {
			return results, errors.New("required validation did not pass")
		}
	}
	return results, nil
}
