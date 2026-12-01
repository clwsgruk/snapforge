package workerprocess

import (
	"errors"
	"os"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// ErrRunRepository identifies a missing or invalid Actions repository.
	ErrRunRepository     = errors.New("run repository must be owner/name (--run-repository or GITHUB_REPOSITORY)")
	errActionsRunID      = errors.New("run ID must be a positive integer (--run-id or GITHUB_RUN_ID)")
	errActionsRunAttempt = errors.New("run attempt must be a positive integer (--run-attempt or GITHUB_RUN_ATTEMPT)")
	errGitHubRunID       = errors.New("GITHUB_RUN_ID must be a positive integer")
	errGitHubRunAttempt  = errors.New("GITHUB_RUN_ATTEMPT must be a positive integer")
)

// RunOverrides marks values that take precedence over the Actions environment.
type RunOverrides struct {
	Repository bool
	ID         bool
	Attempt    bool
}

// ResolveRun validates run coordinates using explicit overrides, environment, then defaults.
func ResolveRun(values operation.Run, overrides RunOverrides) (operation.Run, error) {
	if repository := os.Getenv("GITHUB_REPOSITORY"); !overrides.Repository && repository != "" {
		values.Repository = repository
	}

	if !operation.ValidRepository(values.Repository) {
		return operation.Run{}, ErrRunRepository
	}

	id, err := RunID(values.ID, overrides.ID)
	if err != nil {
		return operation.Run{}, err
	}

	attempt, err := RunAttempt(values.Attempt, overrides.Attempt)
	if err != nil {
		return operation.Run{}, err
	}

	values.ID = id
	values.Attempt = attempt

	return values, nil
}

// RunID resolves a positive run ID from an explicit override or the Actions environment.
func RunID(id int64, override bool) (int64, error) {
	if raw := os.Getenv("GITHUB_RUN_ID"); !override && raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 1 {
			return 0, errGitHubRunID
		}

		id = parsed
	}

	if id < 1 {
		return 0, errActionsRunID
	}

	return id, nil
}

// RunAttempt resolves a positive attempt from an explicit override, environment, or default.
func RunAttempt(attempt int, override bool) (int, error) {
	if raw := os.Getenv("GITHUB_RUN_ATTEMPT"); !override && raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return 0, errGitHubRunAttempt
		}

		attempt = parsed
	}

	if attempt < 1 {
		return 0, errActionsRunAttempt
	}

	return attempt, nil
}

// OutputPath returns the explicit output path or the Actions environment fallback.
func OutputPath(path string, explicit bool) string {
	if explicit {
		return path
	}

	return os.Getenv("GITHUB_OUTPUT")
}
