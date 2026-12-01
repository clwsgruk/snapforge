package main

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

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
