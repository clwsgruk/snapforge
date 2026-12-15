package triage

import (
	"context"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestUnsupportedSnapcraftBaseClassifier(t *testing.T) {
	t.Parallel()

	for _, repository := range []string{"snapcrafters/sublime-text", "snapcrafters/sublime-merge"} {
		t.Run(repository, func(t *testing.T) {
			t.Parallel()

			line := "Failed to pack snap: Base 'core20' is not supported by this version of Snapcraft."

			result, signals, err := New(Registry(), classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Fatal("unsupported base invoked agent")

				return Signal{}, nil
			})).classifySingleJob(t.Context(), Input{
				Finding: observation.Finding{ID: "finding-1", Repository: repository},
				Lines:   []string{"build started", line},
			})
			if err != nil {
				t.Fatalf("Classify(%q) failed: %v", repository, err)
			}

			if result.ClassifierID != "unsupported-snapcraft-base" || result.Disposition != observation.Blocked ||
				!result.Authoritative || result.Confidence != 1 || !slices.Equal(matchIDs(signals), []string{"unsupported-snapcraft-base"}) ||
				result.Recovery != RecoveryOrdinary || !slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary}) || len(result.Validation) != 0 {
				t.Fatalf("Classify(%q) = %#v, signals %#v, want authoritative blocked result", repository, result, signals)
			}

			if len(result.Evidence) != 1 || result.Evidence[0] != line {
				t.Fatalf("Classify(%q) evidence = %#v, want exact diagnostic", repository, result.Evidence)
			}
		})
	}
}

func TestUnsupportedSnapcraftBaseClassifierAbstains(t *testing.T) {
	t.Parallel()

	result, err := (unsupportedSnapcraftBaseClassifier{}).Classify(t.Context(), Input{
		Finding: observation.Finding{Repository: "snapcrafters/example"},
		Lines:   []string{"Base 'core20' selected", "snapcraft completed"},
	})
	if err != nil || result.Matched {
		t.Fatalf("Classify() = %#v, %v, want abstention", result, err)
	}
}
