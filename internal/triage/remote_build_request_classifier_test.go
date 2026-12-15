package triage

import (
	"context"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestRemoteBuildRequestFailureNeverInvokesAgent(t *testing.T) {
	agent := classifierFunc(func(context.Context, Input) (Signal, error) {
		t.Error("agent invoked for deterministic remote-build request failure")

		return Signal{}, nil
	})
	diagnostic := "Build request failed"

	result, signals, err := New(Registry(), agent).classifySingleJob(t.Context(), Input{
		Finding: observation.Finding{
			Repository: "snapcrafters/terraform",
			Kind:       "failed-run",
		},
		EvidenceVersion: EvidenceVersion,
		LineSources:     contiguousSources(make([]string, 6)),
		Lines: []string{
			"snapcraft remote-build",
			diagnostic,
			"For more information, check out: https://documentation.ubuntu.com/snapcraft/9.0.1/explanation/remote-build",
			"Could not find build log",
			"Could not find snap artefact 'terraform_1.16.2_arm64.snap'",
			"Process completed with exit code 1.",
		},
	})
	if err != nil || result.ClassifierID != "remote-build-request" || result.Disposition != observation.Transient || !result.Authoritative || len(signals) != 1 {
		t.Fatalf("classification=%+v, signals=%v, error=%v", result, signals, err)
	}

	if len(result.Evidence) != 1 || result.Evidence[0] != diagnostic {
		t.Fatalf("evidence=%v, want exact request diagnostic", result.Evidence)
	}
}
