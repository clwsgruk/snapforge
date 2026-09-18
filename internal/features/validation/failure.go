package validation

import "fmt"

// Failure reports a completed check that rejected a proposed change. Worker,
// filesystem, and cancellation errors are not failures of the proposed change.
type Failure struct {
	Reason string
}

// Error returns the failed check's diagnostic.
func (f *Failure) Error() string { return f.Reason }

func commandFailure(name string, exit int, err error) error {
	if err != nil {
		return fmt.Errorf("run %s: %w", name, err)
	}

	return &Failure{Reason: fmt.Sprintf("%s exited with status %d", name, exit)}
}
