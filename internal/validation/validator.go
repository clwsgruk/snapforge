// Package validation builds and tests proposed repository changes.
package validation

import (
	"context"
	"errors"
	"fmt"
	"os"
)

var (
	errMissingValidators       = errors.New("at least one validator is required")
	errInvalidValidationInput  = errors.New("validation requires one repository, workspace, and base SHA")
	errValidationUnavailable   = errors.New("failure-specific validation is unavailable")
	errValidationRejected      = errors.New("required validation did not pass")
	errPreflightUnsupported    = errors.New("runner does not support validation tool preflight")
	errValidationNotConfigured = errors.New("failure-specific validation is not configured")
)

// Input identifies an immutable checkout and native build target.
type Input struct {
	ExecutionID        string
	Repository         string
	Workspace          string
	BaseSHA            string
	TreeSHA            string
	PatchDigest        string
	PatchPath          string
	OutputDir          string
	Architecture       string
	RequiredValidators []string
	WorkflowPath       string
}

// CommandResult records one validation command without embedding its full logs.
type CommandResult struct {
	Name       string `json:"name"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	LogPath    string `json:"log_path"`
}

// Result is the structured evidence bound to a change proposal.
// Status is "passed" when the check succeeds, "failed" when it does not pass,
// or "unavailable" when the required validation could not start. Status alone
// does not distinguish a rejected proposal from an operational error: callers
// must inspect the error returned by Validate. In particular, an operational
// error during recovery or a later check can retain a "failed" status.
type Result struct {
	ValidatorID              string          `json:"validator_id"`
	Status                   string          `json:"status"`
	Diagnostic               string          `json:"diagnostic,omitempty"`
	Architecture             string          `json:"architecture"`
	SnapDigest               string          `json:"snap_digest,omitempty"`
	Commands                 []CommandResult `json:"commands"`
	UnvalidatedArchitectures []string        `json:"unvalidated_architectures"`
}

// Validator performs one isolated validation strategy or reports that it is unavailable.
// Validate returns partial command evidence on error. A completed check that
// rejects the proposal returns a *Failure; worker, filesystem and cancellation
// errors retain their operational causes instead. A nil error and "passed"
// status are both required for acceptance.
type Validator interface {
	ID() string
	Validate(context.Context, Input) (Result, error)
}

// Registry is an explicit ordered set of required validators.
type Registry struct {
	validators []Validator
}

// New returns a registry that requires every configured validator to pass.
func New(validators ...Validator) (*Registry, error) {
	if len(validators) == 0 {
		return nil, errMissingValidators
	}

	return &Registry{validators: validators}, nil
}

// Validate runs required validators in order, stopping on unavailable or failed evidence.
// It removes the transient built snap after all dependent checks finish, including
// on failure, while preserving command logs and structured results.
func (r *Registry) Validate(ctx context.Context, input Input) (results []Result, err error) {
	defer func() {
		removeValidationSnapCleanupErr := removeValidationSnap(input.OutputDir)
		if removeValidationSnapCleanupErr != nil {
			// Cleanup failure is operational, even when a completed check also failed.
			// Retain the validation error as diagnostic text, not an unwrap target.
			err = fmt.Errorf("remove temporary validation snap: %w (validation error: %s)", removeValidationSnapCleanupErr, fmt.Sprint(err))
		}
	}()

	if input.Repository == "" || input.Workspace == "" || input.BaseSHA == "" {
		return nil, errInvalidValidationInput
	}

	results = []Result{}

	if !r.Supports(input.RequiredValidators) {
		return nil, errValidationUnavailable
	}

	for _, validator := range r.validators {
		result, err := validator.Validate(ctx, input)
		if result.Architecture == "" {
			result.Architecture = input.Architecture
		}

		if result.Commands == nil {
			result.Commands = []CommandResult{}
		}

		if result.UnvalidatedArchitectures == nil {
			result.UnvalidatedArchitectures = []string{}
		}

		if failure, ok := errors.AsType[*Failure](err); ok {
			result.Diagnostic = failure.Error()
		}

		results = append(results, result)
		if err != nil {
			return results, err
		}

		if result.Status != "passed" {
			return results, errValidationRejected
		}
	}

	return results, nil
}

// Supports reports whether every required failure-specific validator is configured.
// Native snap packing alone never satisfies workflow, architecture or desktop checks.
func (r *Registry) Supports(required []string) bool {
	if r == nil {
		return false
	}

	for _, id := range required {
		found := false
		for _, validator := range r.validators {
			found = found || validator.ID() == id
		}

		if !found {
			return false
		}
	}

	return true
}

// ToolChecker verifies executables on the dedicated runner, not on the API host.
type ToolChecker interface {
	CheckTools(context.Context, []string) error
}

func checkTools(ctx context.Context, runner CommandRunner, names ...string) error {
	checker, ok := runner.(ToolChecker)
	if !ok {
		return errPreflightUnsupported
	}

	return checker.CheckTools(ctx, names)
}

// Preflight verifies configured capabilities and their tool availability before
// any remediation agent starts. An older runner cannot silently bypass this gate.
func (r *Registry) Preflight(ctx context.Context, required []string) error {
	if !r.Supports(required) {
		return errValidationNotConfigured
	}

	for _, validator := range r.validators {
		if checker, ok := validator.(interface{ Preflight(context.Context) error }); ok {
			preflightErr := checker.Preflight(ctx)
			if preflightErr != nil {
				return preflightErr
			}
		}
	}

	return nil
}

// removeValidationSnap removes only the transient snap, preserving logs and
// extracted desktop files. The registry calls it after every validator returns.
func removeValidationSnap(directory string) error {
	if directory == "" {
		return nil
	}

	root, err := os.OpenRoot(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }() // Removal determines cleanup success.

	removeErr := root.Remove("validation.snap")
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return removeErr
	}

	return nil
}
