package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

type classifySetupTest struct {
	name             string
	imagePull        string
	credential       string
	credentialStatus string
	outcome          operation.Outcome
}

func TestClassifyCommandReportsTypedSetupOutcome(t *testing.T) {
	for _, test := range []classifySetupTest{
		{name: "image pull failed", imagePull: "failure", credential: "skipped", outcome: operation.OutcomeAgentImagePullFailed},
		{name: "credential runner unavailable", imagePull: "success", credential: "failure", outcome: operation.OutcomeWorkerError},
		{name: "provider key missing", imagePull: "success", credential: "success", credentialStatus: "missing", outcome: operation.OutcomeProviderKeyMissing},
		{name: "incomplete success", imagePull: "success", credential: "success"},
		{name: "invalid outcome", imagePull: "unexpected", credential: "skipped"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testClassifySetupOutcome(t, test)
		})
	}
}

func testClassifySetupOutcome(t *testing.T, test classifySetupTest) {
	t.Helper()
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")

	root := t.TempDir()
	output := filepath.Join(root, "envelope.json")
	outputs := filepath.Join(root, "github-output")
	t.Setenv("GITHUB_OUTPUT", outputs)

	err := executeWorkerCommand(t, testWorkerDependencies(nil, nil), "classify",
		"--operation-id", "op-classify-0123456789abcdef0123456789abcdef", "--target-repository", "snapcrafters/example",
		"--finding-id", "finding-example", "--workspace-root", root, "--private-output-root", root,
		"--output", output, "--agent-image-outcome", test.imagePull,
		"--agent-credential-outcome", test.credential, "--agent-credential-status", test.credentialStatus)
	if test.outcome == "" {
		if err == nil {
			t.Fatal("classification accepted an invalid setup outcome")
		}

		if _, err := os.Stat(outputs); !os.IsNotExist(err) {
			t.Fatalf("invalid setup produced GitHub outputs: %v", err)
		}

		return
	}

	if err != nil {
		t.Fatalf("classification command: %v", err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != test.outcome || envelope.EventID != "evt-classify-42-1" || envelope.Run.Attempt != 1 {
		t.Fatalf("envelope = %+v, want %s, error = %v", envelope, test.outcome, err)
	}

	coordinates, err := os.ReadFile(outputs)
	if err != nil || !strings.Contains(string(coordinates), "event-id=evt-classify-42-1\nrun-attempt=1\n") {
		t.Fatalf("GitHub outputs = %q, %v", coordinates, err)
	}
}
