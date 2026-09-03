package triage

import (
	"context"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type classifierFunc func(context.Context, Input) (Signal, error)

func (classifierFunc) ID() string { return "test-agent" }

func (f classifierFunc) Classify(ctx context.Context, input Input) (Signal, error) {
	return f(ctx, input)
}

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

func TestUnknownAgentSignalAlwaysRequiresReview(t *testing.T) {
	t.Parallel()
	agent := classifierFunc(func(context.Context, Input) (Signal, error) {
		return Signal{Matched: true, Disposition: harness.Unknown, Confidence: 0.99}, nil
	})
	result, _, err := New(nil, agent).Classify(t.Context(), Input{
		Finding: harness.Finding{ID: "finding-1", Repository: "snapcrafters/example"},
	})
	if err != nil {
		t.Fatalf("Classify() failed: %v", err)
	}
	if result.Authoritative {
		t.Fatalf("Classify() = %#v, want unknown result to require review", result)
	}
}
