package observation

import (
	"fmt"
	"regexp"
)

var runRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// AttemptURL links to the observed attempt, never GitHub's mutable latest run
// view. Missing coordinates produce no link rather than guessing an attempt.
func (r WorkflowRun) AttemptURL() string {
	if !runRepository.MatchString(r.Repository) {
		return ""
	}

	return FormatAttemptURL(r.Repository, r.ID, r.Attempt)
}

// FormatAttemptURL links an exact attempt in an already validated repository.
// Operations can include leading punctuation that observed run names exclude.
func FormatAttemptURL(repository string, id int64, attempt int) string {
	if repository == "" || id <= 0 || attempt <= 0 {
		return ""
	}

	return fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", repository, id, attempt)
}
