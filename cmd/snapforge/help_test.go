package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestHelpResolvesCompleteCommandPaths(t *testing.T) {
	tests := []struct {
		name string
		path []string
	}{
		{name: "root"},
		{name: "group", path: []string{"scan"}},
		{name: "leaf", path: []string{"scan", "discover"}},
		{name: "legacy", path: []string{"discover"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, stderr, err := workerHelp(t, append([]string{"help"}, test.path...))
			if err != nil || stderr != "" {
				t.Fatalf("help stdout = %q, stderr = %q, err = %v", out, stderr, err)
			}

			for _, flag := range []string{"--help", "-h"} {
				want, stderr, err := workerHelp(t, append(slices.Clone(test.path), flag))
				if err != nil || stderr != "" || out == "" || out != want {
					t.Errorf("%s help stdout = %q, stderr = %q, err = %v", flag, want, stderr, err)
				}
			}
		})
	}
}

func TestHelpRejectsUnknownOrTrailingPathWithoutEchoingIt(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a", 36)
	for _, path := range [][]string{
		{secret},
		{"scan", secret},
		{"scan", "discover", secret},
		{"discover", secret},
	} {
		out, stderr, err := workerHelp(t, append([]string{"help"}, path...))
		if err == nil || out != "" || !strings.Contains(stderr, "unknown help command") || strings.Contains(stderr, secret) {
			t.Errorf("help on path of length %d produced stdout = %q, stderr = %q, err = %v", len(path), out, stderr, err)
		}
	}
}

func TestHelpDocumentsActionArtifactsAndStagingInputs(t *testing.T) {
	action, _, err := workerHelp(t, []string{"action", "--help"})
	if err != nil {
		t.Fatalf("action help: %v", err)
	}

	for _, text := range []string{"--request", "--work-dir", "envelope-raw.json", "envelope.json", "GITHUB_OUTPUT"} {
		if !strings.Contains(action, text) {
			t.Errorf("action help is missing %s", text)
		}
	}

	stage, _, err := workerHelp(t, []string{"repair", "stage", "--help"})
	if err != nil {
		t.Fatalf("repair stage help: %v", err)
	}

	for _, text := range []string{
		"--validation-envelope", "--validation-event-id", "--candidate", "--workspace-root", "--output",
		"GITHUB_REPOSITORY", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT",
	} {
		if !strings.Contains(stage, text) {
			t.Errorf("repair stage help is missing %s", text)
		}
	}
}

func workerHelp(t *testing.T, args []string) (string, string, error) {
	t.Helper()

	command := newRootCommand()
	var stdout, stderr bytes.Buffer

	command.SetOut(&stdout)
	command.SetErr(&stderr)
	command.SetArgs(args)

	err := command.ExecuteContext(t.Context())
	if err != nil {
		reportError(&stderr, err)
	}

	return stdout.String(), stderr.String(), err
}
