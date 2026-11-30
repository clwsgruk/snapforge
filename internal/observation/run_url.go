package observation

import (
	"fmt"
	"regexp"
)

var runRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// AttemptURL links to the observed attempt, never GitHub's mutable latest run
// view. Missing coordinates produce no link rather than guessing an attempt.
func (r WorkflowRun) AttemptURL() string {
	if r.ID <= 0 || r.Attempt <= 0 || !runRepository.MatchString(r.Repository) {
		return ""
	}

	return fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", r.Repository, r.ID, r.Attempt)
}
