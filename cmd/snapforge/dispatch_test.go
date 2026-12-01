package main

import (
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

				stdout, stderr, err := captureWorkerCommand(t, args)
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

	stdout, stderr, err := captureWorkerCommand(t, args)
	if err != nil || stdout != "" ||
		!strings.Contains(stderr, "Skipping dispatch") || !strings.Contains(stderr, repairAgentDigestSetting) {
		t.Fatalf("skip feedback: stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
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

func TestAutomaticEffectDispatchUsesPublishedProducerAttempt(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "8")
	t.Setenv("GITHUB_RUN_ATTEMPT", "3")

	run, err := automaticEffectSourceRun("monitor.yml", 2, true)
	if err != nil || run.Attempt != 2 || run.ID != 8 || run.Workflow != "monitor.yml" {
		t.Fatalf("reused producer run = %+v, err = %v", run, err)
	}

	run, err = automaticEffectSourceRun("monitor.yml", 0, false)
	if err != nil || run.Attempt != 3 {
		t.Fatalf("current producer run = %+v, err = %v", run, err)
	}

	for _, attempt := range []int{0, 4} {
		if _, err := automaticEffectSourceRun("monitor.yml", attempt, true); err == nil {
			t.Errorf("source attempt %d was accepted", attempt)
		}
	}

	err = executeWorkerCommand(t, testWorkerDependencies(nil, io.ErrUnexpectedEOF),
		"dispatch", "--kind", "repair", "--source-run-attempt", "2")
	if !errors.Is(err, errDispatchScope) {
		t.Errorf("repair dispatch with a producer attempt = %v", err)
	}
}
