package main

import (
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
		{name: "leaf", path: []string{"scan", "observe"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, stderr, err := captureWorkerCommand(t, append([]string{"help"}, test.path...))
			if err != nil || stderr != "" {
				t.Fatalf("help stdout = %q, stderr = %q, err = %v", out, stderr, err)
			}

			for _, flag := range []string{"--help", "-h"} {
				want, stderr, err := captureWorkerCommand(t, append(slices.Clone(test.path), flag))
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
		{"scan", "observe", secret},
	} {
		out, stderr, err := captureWorkerCommand(t, append([]string{"help"}, path...))
		if err == nil || out != "" || !strings.Contains(stderr, "unknown help command") || strings.Contains(stderr, secret) {
			t.Errorf("help on path of length %d produced stdout = %q, stderr = %q, err = %v", len(path), out, stderr, err)
		}
	}
}

func TestHelpDocumentsActionArtifactsAndStagingInputs(t *testing.T) {
	action, _, err := captureWorkerCommand(t, []string{"action", "execute", "--help"})
	if err != nil {
		t.Fatalf("action help: %v", err)
	}

	for _, text := range []string{"--operation-id", "--work-dir", "GITHUB_OUTPUT"} {
		if !strings.Contains(action, text) {
			t.Errorf("action help is missing %s", text)
		}
	}

	stage, _, err := captureWorkerCommand(t, []string{"repair", "stage", "--help"})
	if err != nil {
		t.Fatalf("repair stage help: %v", err)
	}

	for _, text := range []string{
		"--operation-id", "--validation-event-id", "--workspace-root", "--result-dir", "GITHUB_OUTPUT",
	} {
		if !strings.Contains(stage, text) {
			t.Errorf("repair stage help is missing %s", text)
		}
	}
}
