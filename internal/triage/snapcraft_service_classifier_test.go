package triage

import (
	"context"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestSnapcraftServiceErrorsNeverInvokeAgent(t *testing.T) {
	for _, tc := range []struct {
		name         string
		diagnostic   string
		wantID       string
		wantRecovery RecoveryPolicy
	}{
		{name: "server error", diagnostic: "2026-09-05T10:42:58.4948885Z snapcraft internal error: ServerError()", wantID: "snapcraft-service", wantRecovery: RecoveryOrdinary},
		{name: "bad request", diagnostic: "2026-09-09T15:55:06.4087954Z snapcraft internal error: BadRequest()", wantID: "snapcraft-bad-request", wantRecovery: RecoverySnapcraftBadRequest},
		{name: "SSL EOF", diagnostic: "2026-09-11T17:52:15Z snapcraft internal error: SSLEOFError(8, 'EOF occurred in violation of protocol (_ssl.c:2406)')", wantID: "snapcraft-service", wantRecovery: RecoveryOrdinary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Error("agent invoked for deterministic Snapcraft service failure")

				return Signal{}, nil
			})

			result, signals, err := New(Registry(), agent).classifySingleJob(t.Context(), Input{
				Finding: observation.Finding{
					Repository: "snapcrafters/audacity",
					Kind:       "failed-run",
				},
				Lines: []string{"Building: arm64", tc.diagnostic, "Could not find build log", "Could not find snap artefact 'audacity_3.7.9_arm64.snap'", "Process completed with exit code 1."},
			})
			if err != nil {
				t.Fatalf("classify service error: %v", err)
			}

			if !slices.Equal(matchIDs(signals), []string{tc.wantID}) || len(result.Validation) != 0 || !slices.Equal(result.Constraints, []RecoveryPolicy{tc.wantRecovery}) {
				t.Fatalf("unexpected matches or requirements: matches=%+v signal=%+v", signals, result)
			}

			if result.ClassifierID != tc.wantID {
				t.Errorf("classifier = %q, want %q", result.ClassifierID, tc.wantID)
			}

			if result.Disposition != observation.Transient {
				t.Errorf("disposition = %q, want transient", result.Disposition)
			}

			if !result.Authoritative {
				t.Error("service failure must be authoritative")
			}

			if !slices.Equal(result.Evidence, []string{tc.diagnostic}) {
				t.Errorf("evidence = %v, want [%s]", result.Evidence, tc.diagnostic)
			}

			if result.Recovery != tc.wantRecovery {
				t.Errorf("recovery = %q, want %q", result.Recovery, tc.wantRecovery)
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
		if err != nil || result.Disposition == observation.Transient {
			t.Fatalf("classification of %v=%+v, error=%v, want no authoritative transient", lines, result, err)
		}
	}
}
