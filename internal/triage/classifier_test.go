package triage

import (
	"context"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type classifierFunc func(context.Context, Input) (Signal, error)

func (classifierFunc) ID() string { return "test-agent" }

func (f classifierFunc) Classify(ctx context.Context, input Input) (Signal, error) {
	return f(ctx, input)
}

func TestStrongDeterministicSignalCannotBeOverridden(t *testing.T) {
	t.Parallel()

	finding := observation.Finding{
		ID:         "finding-1",
		Repository: "snapcrafters/example",
	}

	result, signals, err := New(Registry(), nil).Classify(t.Context(), Input{
		Finding: finding,
		Lines:   []string{"failed to download archive https://codeload.github.com/example"},
	})
	if err != nil {
		t.Fatalf("Classify() failed: %v", err)
	}

	if result.Disposition != observation.Transient || !result.Authoritative || len(signals) != 1 {
		t.Fatalf("Classify() = %#v, signals %#v, want authoritative transient", result, signals)
	}
}

func TestUnknownAgentSignalAlwaysRequiresReview(t *testing.T) {
	t.Parallel()

	agent := classifierFunc(func(context.Context, Input) (Signal, error) {
		return Signal{
			Matched:     true,
			Disposition: observation.Unknown,
			Confidence:  0.99,
		}, nil
	})

	result, _, err := New(nil, agent).Classify(t.Context(), Input{
		Finding: observation.Finding{
			ID:         "finding-1",
			Repository: "snapcrafters/example",
		},
	})
	if err != nil {
		t.Fatalf("Classify() failed: %v", err)
	}

	if result.Authoritative {
		t.Fatalf("Classify() = %#v, want unknown result to require review", result)
	}
}

// contiguousSources supplies an explicitly untrimmed, single-operation unit input.
// Collection replay tests exercise real extraction and operation segmentation.
func contiguousSources(lines []string) []LineSource {
	sources := make([]LineSource, len(lines))

	for i := range lines {
		sources[i] = LineSource{
			Line:    i + 1,
			Segment: 1,
		}
	}

	return sources
}

// capturedJobs attaches current, contiguous provenance to synthetic log snippets.
// Tests for evidence gaps supply their own positions.
func capturedJobs(jobs []JobEvidence) []JobEvidence {
	result := slices.Clone(jobs)
	for i := range result {
		result[i].EvidenceVersion = EvidenceVersion
		result[i].LineSources = contiguousSources(result[i].Lines)
	}

	return result
}

func TestRegisteredRuleIdentities(t *testing.T) {
	seen := make(map[string]bool)
	for _, rule := range Registry() {
		if rule.ID() == "" || rule.Family() == "" || seen[rule.ID()] {
			t.Errorf("missing identity or family, or duplicate ID: %T (%q, %q)", rule, rule.ID(), rule.Family())
		}

		seen[rule.ID()] = true
	}
}
