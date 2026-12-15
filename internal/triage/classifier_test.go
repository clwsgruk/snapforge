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

// classifySingleJob runs the real routing policy with a complete failed job.
// Tests for incomplete sources and mixed results supply explicit jobs instead.
func (s *Service) classifySingleJob(ctx context.Context, input Input) (Signal, []Match, error) {
	jobs := capturedJobs([]JobEvidence{{
		ID: "1", Conclusion: "failure", Complete: true, Name: input.JobName, Lines: input.Lines, Annotations: input.Annotations,
	}})
	if input.LineSources != nil {
		jobs[0].LineSources = input.LineSources
		jobs[0].EvidenceVersion = input.EvidenceVersion
	}

	decision, audit, err := s.ClassifyJobs(ctx, input, jobs, true)
	if err != nil {
		return Signal{}, nil, err
	}

	return decision, audit[0].Matches, nil
}

func TestUnknownAgentSignalAlwaysRequiresReview(t *testing.T) {
	t.Parallel()

	calls := 0
	agent := classifierFunc(func(context.Context, Input) (Signal, error) {
		calls++

		return Signal{
			Matched:     true,
			Disposition: observation.Unknown,
			Confidence:  0.99,
		}, nil
	})

	result, _, err := New(nil, agent).classifySingleJob(t.Context(), Input{
		Finding: observation.Finding{
			ID:         "finding-1",
			Repository: "snapcrafters/example",
		},
	})
	if err != nil {
		t.Fatalf("Classify() failed: %v", err)
	}

	if calls != 1 || result.Authoritative || !result.ReviewRequired {
		t.Fatalf("calls = %d, result = %#v, want one unknown result requiring review", calls, result)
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
