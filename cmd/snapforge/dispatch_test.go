package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestAgentDispatchDigestFeedback(t *testing.T) {
	const malformed = "invalid-image-digest-example-secret"

	commands := map[string][]string{
		"grouped repair":         {"dispatch", "--kind", "repair"},
		"grouped classification": {"dispatch", "--kind", "classification"},
		"legacy repair":          {"route-repairs"},
		"legacy classification":  {"route-classifications"},
	}

	for name, args := range commands {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_REPOSITORY", "invalid-controller")
			t.Setenv("GITHUB_TOKEN", "")

			t.Run("unset", func(t *testing.T) {
				t.Setenv(repairAgentDigestSetting, "")

				if err := os.Unsetenv(repairAgentDigestSetting); err != nil {
					t.Fatalf("unset repair agent digest: %v", err)
				}

				assertDispatchSkip(t, args)
			})

			t.Run("explicit empty", func(t *testing.T) {
				t.Setenv(repairAgentDigestSetting, "")
				assertDispatchSkip(t, args)
			})

			t.Run("malformed", func(t *testing.T) {
				t.Setenv(repairAgentDigestSetting, malformed)

				stdout, stderr, err := dispatchCommand(t, args)
				if !errors.Is(err, errRouteAgentDigest) || stdout != "" ||
					!strings.Contains(stderr, repairAgentDigestSetting) || !strings.Contains(stderr, "sha256:") ||
					strings.Contains(stderr, malformed) {
					t.Fatalf("bad digest feedback: stdout=%q stderr=%q err=%v", stdout, stderr, err)
				}
			})
		})
	}
}

func assertDispatchSkip(t *testing.T, args []string) {
	t.Helper()

	stdout, stderr, err := dispatchCommand(t, args)
	if err != nil || stdout != "" ||
		!strings.Contains(stderr, "Skipping dispatch") || !strings.Contains(stderr, repairAgentDigestSetting) {
		t.Fatalf("skip feedback: stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
}

func dispatchCommand(t *testing.T, args []string) (string, string, error) {
	t.Helper()

	var stdout, stderr bytes.Buffer

	root := newRootCommand()
	root.SetArgs(args)
	root.SetOut(&stdout)
	root.SetErr(&stderr)

	err := root.ExecuteContext(t.Context())
	if err != nil {
		reportError(&stderr, err)
	}

	return stdout.String(), stderr.String(), err
}

func TestAutomaticEffectDispatchIgnoresAgentDigest(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "1")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")
	t.Setenv(repairAgentDigestSetting, "malformed")

	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)

	err := executeWorkerCommand(t, dependencies, "dispatch", "--kind", "automatic-effect")
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("automatic-effect dispatch returned %v, want %v", err, io.ErrUnexpectedEOF)
	}
}
