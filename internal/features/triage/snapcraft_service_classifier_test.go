package triage

import (
	"context"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestSnapcraftServiceErrorsNeverInvokeAgent(t *testing.T) {
	for _, diagnostic := range []string{
		"2026-09-05T10:42:58.4948885Z snapcraft internal error: ServerError()",
		"2026-09-09T15:55:06.4087954Z snapcraft internal error: BadRequest()",
		"2026-09-11T17:52:15Z snapcraft internal error: SSLEOFError(8, 'EOF occurred in violation of protocol (_ssl.c:2406)')",
	} {
		t.Run(diagnostic, func(t *testing.T) {
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Error("agent invoked for deterministic Snapcraft service failure")

				return Signal{}, nil
			})
			result, signals, err := New(Registry(), agent).Classify(t.Context(), Input{
				Finding: harness.Finding{
					Repository: "snapcrafters/audacity",
					Kind:       "failed-run",
				},
				Lines: []string{"Building: arm64", diagnostic, "Could not find build log", "Could not find snap artefact 'audacity_3.7.9_arm64.snap'", "Process completed with exit code 1."},
			})

			wantID := "snapcraft-service"
			if strings.Contains(diagnostic, "BadRequest") {
				wantID = "snapcraft-bad-request"
			}

			if err != nil || result.ClassifierID != wantID || result.Disposition != harness.Transient || !result.Authoritative || len(signals) != 1 {
				t.Fatalf("classification=%+v, signals=%v, error=%v", result, signals, err)
			}

			if len(result.Evidence) != 1 || result.Evidence[0] != diagnostic {
				t.Fatalf("evidence=%v, want exact service diagnostic", result.Evidence)
			}

			if strings.Contains(strings.ToLower(diagnostic), "badrequest") && result.Recovery != RecoverySnapcraftBadRequest {
				t.Fatalf("recovery=%q, want %q", result.Recovery, RecoverySnapcraftBadRequest)
			}
		})
	}
}

func TestUnrelatedServerErrorsAreNotAuthoritativeServiceFailures(t *testing.T) {
	for _, lines := range [][]string{
		{"application test failed: ServerError()"},
		{"snapcraft internal error: ValueError()", "application test failed: ServerError()"},
	} {
		result, err := (snapcraftServiceClassifier{}).Classify(t.Context(), Input{Lines: lines})
		if err != nil || result.Disposition == harness.Transient {
			t.Fatalf("classification of %v=%+v, error=%v, want no authoritative transient", lines, result, err)
		}
	}
}
