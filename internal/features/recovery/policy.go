package recovery

import "errors"

// IsPolicyError reports whether a rerun was refused by its input, attempt,
// conclusion, or head binding rather than by a GitHub transport failure.
func IsPolicyError(err error) bool {
	return errors.Is(err, errInvalidRerunInput) || errors.Is(err, errChangedRunHead) || errors.Is(err, errChangedRunAttempt)
}
