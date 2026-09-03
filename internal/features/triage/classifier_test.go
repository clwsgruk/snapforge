package triage

import (
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

func TestStrongDeterministicSignalCannotBeOverridden(t *testing.T) {
	t.Parallel()
	finding := harness.Finding{ID: "finding-1", Repository: "snapcrafters/example"}
	result, signals, err := New(Registry(), nil).Classify(t.Context(), Input{
		Finding: finding,
		Lines:   []string{"failed to download archive https://codeload.github.com/example"},
	})
	if err != nil {
		t.Fatalf("Classify() failed: %v", err)
	}
	if result.Disposition != harness.Transient || !result.Authoritative || len(signals) != 1 {
		t.Fatalf("Classify() = %#v, signals %#v, want authoritative transient", result, signals)
	}
}
