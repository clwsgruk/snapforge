package workerprocess

import (
	"errors"
	"strconv"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestResolveActionsRunParsesRunCoordinates(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.Integers[int64](1, 1<<62))
		attempt := hegel.Draw(ht, hegel.Integers(1, 100))

		t.Setenv("GITHUB_RUN_ID", strconv.FormatInt(id, 10))
		t.Setenv("GITHUB_RUN_ATTEMPT", strconv.Itoa(attempt))

		value, err := ResolveRun(operation.Run{Workflow: operation.MonitorWorkflow}, RunOverrides{})

		want := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: id, Attempt: attempt}
		if err != nil || value != want {
			ht.Fatalf("Actions run = %+v, %v, want %+v", value, err, want)
		}
	}, hegel.WithTestCases(20))
}

func TestInvalidActionsRunIsRejected(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "example/controller")
	t.Setenv("GITHUB_RUN_ID", "0")
	t.Setenv("GITHUB_RUN_ATTEMPT", "0")

	_, err := ResolveRun(operation.Run{Workflow: operation.MonitorWorkflow, ID: 1, Attempt: 1}, RunOverrides{})
	if !errors.Is(err, errGitHubRunID) {
		t.Fatalf("zero ambient run ID error = %v", err)
	}

	_, err = ResolveRun(operation.Run{Workflow: operation.MonitorWorkflow, ID: 1, Attempt: 1}, RunOverrides{ID: true})
	if !errors.Is(err, errGitHubRunAttempt) {
		t.Fatalf("zero ambient run attempt error = %v", err)
	}

	_, err = ResolveRun(operation.Run{Workflow: operation.MonitorWorkflow, ID: 0, Attempt: 1}, RunOverrides{ID: true})
	if !errors.Is(err, errActionsRunID) {
		t.Fatalf("zero explicit run ID error = %v", err)
	}
}
