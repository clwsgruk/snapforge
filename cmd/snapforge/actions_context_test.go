package main

import (
	"errors"
	"strconv"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
	"hegel.dev/go/hegel"
)

func TestResolveActionsRunParsesRunCoordinates(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.Integers[int64](1, 1<<62))
		attempt := hegel.Draw(ht, hegel.Integers(1, 100))

		t.Setenv("GITHUB_RUN_ID", strconv.FormatInt(id, 10))
		t.Setenv("GITHUB_RUN_ATTEMPT", strconv.Itoa(attempt))

		value, err := resolveActionsRun(operation.Run{Workflow: "monitor.yml"}, actionsRunOverrides{})

		want := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: id, Attempt: attempt}
		if err != nil || value != want {
			ht.Fatalf("Actions run = %+v, %v, want %+v", value, err, want)
		}
	}, hegel.WithTestCases(20))
}

func TestActionsRunFlagsOverrideAmbientMetadata(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "ambient/repo")
	t.Setenv("GITHUB_RUN_ID", "malformed")
	t.Setenv("GITHUB_RUN_ATTEMPT", "malformed")
	t.Setenv("GITHUB_OUTPUT", "ambient-output")

	cmd := &cobra.Command{Use: "test"}
	ac := bindRunFlags(cmd, "default.yml", "", 1)

	var output string
	cmd.Flags().StringVar(&output, "github-output", "", "")

	err := cmd.ParseFlags([]string{
		"--run-repository", "example/controller", "--run-id", "5", "--run-attempt", "2",
		"--workflow", "decision.yml", "--job-id", "10", "--github-output=",
	})
	if err != nil {
		t.Fatalf("parse flags: %v", err)
	}

	value, err := ac.run(cmd)

	want := operation.Run{Repository: "example/controller", Workflow: "decision.yml", ID: 5, Attempt: 2, JobID: 10}
	if err != nil || value != want {
		t.Fatalf("Actions run = %+v, %v, want %+v", value, err, want)
	}

	if path := githubOutputPath(cmd, output); path != "" {
		t.Fatalf("GitHub output = %q, want disabled via explicit empty flag", path)
	}
}

func TestInvalidActionsRunIsRejected(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "example/controller")
	t.Setenv("GITHUB_RUN_ID", "0")
	t.Setenv("GITHUB_RUN_ATTEMPT", "0")

	_, err := resolveActionsRun(operation.Run{Workflow: "monitor.yml", ID: 1, Attempt: 1}, actionsRunOverrides{})
	if !errors.Is(err, errGitHubRunID) {
		t.Fatalf("zero ambient run ID error = %v", err)
	}

	_, err = resolveActionsRun(operation.Run{Workflow: "monitor.yml", ID: 1, Attempt: 1}, actionsRunOverrides{ID: true})
	if !errors.Is(err, errGitHubRunAttempt) {
		t.Fatalf("zero ambient run attempt error = %v", err)
	}

	_, err = resolveActionsRun(operation.Run{Workflow: "monitor.yml", ID: 0, Attempt: 1}, actionsRunOverrides{ID: true})
	if !errors.Is(err, errActionsRunID) {
		t.Fatalf("zero explicit run ID error = %v", err)
	}
}
