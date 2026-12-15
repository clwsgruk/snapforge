package validation

import (
	"errors"
	"fmt"
)

// Failure reports a completed check that rejected a proposed change. Worker,
// filesystem, and cancellation errors are not failures of the proposed change.
type Failure struct {
	Reason string
}

// Error returns the failed check's diagnostic.
func (f *Failure) Error() string { return f.Reason }

// IsRejected reports a completed validator decision that the candidate did not
// pass, rather than an operational failure.
func IsRejected(err error) bool {
	var failure *Failure

	return errors.As(err, &failure) || errors.Is(err, errValidationRejected)
}

// IsUnavailable reports that a required validator could not run. Callers must
// not turn this infrastructure state into feedback for another model attempt.
func IsUnavailable(err error) bool {
	return errors.Is(err, errValidationGuest) || errors.Is(err, errValidationUnavailable) || errors.Is(err, errValidationNotConfigured) ||
		errors.Is(err, errPreflightUnsupported) || errors.Is(err, errMissingSnapcraftRunner) ||
		errors.Is(err, errMissingWorkflowRunner) || errors.Is(err, errMissingDesktopRunner) || errors.Is(err, errGuestSpreadPolicy)
}

func commandFailure(name string, exit int, err error) error {
	if err != nil {
		return fmt.Errorf("run %s: %w", name, err)
	}

	return &Failure{Reason: fmt.Sprintf("%s exited with status %d", name, exit)}
}

// A failed cleanup is operational. Preserve other operational causes but only
// include a validator decision as text so it cannot trigger another repair.
func cleanupFailure(cleanup, validation error) error {
	if IsRejected(validation) || IsUnavailable(validation) {
		return fmt.Errorf("%w (validation error: %s)", cleanup, validation.Error())
	}

	return errors.Join(cleanup, validation)
}
