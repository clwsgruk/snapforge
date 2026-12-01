package triage

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestResolverRolesExplainAuthorityWithoutGrantingIt(t *testing.T) {
	matches := []Match{
		{ClassifierID: "first", Matched: true, Disposition: observation.Transient, Confidence: 0.95},
		{ClassifierID: "second", Matched: true, Disposition: observation.Transient, Confidence: 0.90},
		{ClassifierID: "weak", Matched: true, Disposition: observation.Unknown, Confidence: 0.40},
	}

	decision := resolveMatches(matches)
	if !decision.Authoritative || matches[0].Role != "representative" || matches[1].Role != "supporting" || matches[2].Role != "weak" {
		t.Fatalf("consensus roles do not explain the decision: decision=%+v matches=%+v", decision, matches)
	}

	matches[2].ConflictsWithAutomatic = true

	decision = resolveMatches(matches)
	if decision.Authoritative || !decision.ReviewRequired {
		t.Fatalf("conditional veto lost review requirement: %+v", decision)
	}

	for _, match := range matches {
		if match.Role != "conflict" {
			t.Errorf("vetoed job match %s has role %q, want conflict", match.ClassifierID, match.Role)
		}
	}

	matches[2].HumanReview = true
	resolveMatches(matches)

	if matches[2].Role != "review-only" {
		t.Errorf("unconditional review role = %q", matches[2].Role)
	}
}
