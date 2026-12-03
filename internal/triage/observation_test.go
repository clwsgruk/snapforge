package triage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestAssessmentValidForMatchesBindingOracle(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		finding := observation.Finding{ID: "finding-property", Repository: "snapcrafters/example"}
		assessedAt := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		finding.SourceURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/2", finding.Repository, hegel.Draw(ht, hegel.Integers[int64](1, 1<<52)))
		input := AssessmentInput{
			Finding: finding, ObservationRef: "scan:property", BaseSHA: "0123456789012345678901234567890123456789",
			Jobs:     capturedJobs([]JobEvidence{{ID: "42", Conclusion: "failure", Complete: true, Lines: []string{"unknown"}}}),
			Complete: true, AssessedAt: assessedAt,
		}

		assessment, err := New(nil, nil).Assess(t.Context(), input)
		if err != nil {
			ht.Fatalf("assess baseline: %v", err)
		}

		if assessment.Classification.SourceURL != finding.SourceURL {
			ht.Fatal("assessment did not retain its failed workflow")
		}

		mutation := hegel.Draw(ht, hegel.Integers(0, 7))
		switch mutation {
		case 1:
			finding.ID = "finding-other"
		case 2:
			finding.Repository = "snapcrafters/other"
		case 3:
			input.ObservationRef = "scan:other"
		case 4:
			assessedAt = assessedAt.Add(time.Second)
		case 5:
			assessment.Classification.Confidence = math.NaN()
		case 6:
			finding.SourceURL += "3"
		case 7:
			assessment.Classification.SourceURL = "" // Previously published assessment.
		}

		valid := assessment.ValidFor(finding, input.ObservationRef, assessedAt)
		if valid != (mutation == 0 || mutation == 7) {
			ht.Fatalf("ValidFor() = %t after mutation %d, want %t", valid, mutation, mutation == 0 || mutation == 7)
		}
	})
}

func TestAssessmentIsStableRedactedAndMarksAgentWork(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		withRule := hegel.Draw(ht, hegel.Booleans())
		rules := []Rule{}

		if withRule {
			rules = append(rules, fixedRule{id: "property-rule", match: Match{
				Matched: true, Disposition: observation.NonTransient, Confidence: 1,
				Summary: "authorization: bearer " + secret, Evidence: []string{"token " + secret},
				Validation: []string{"github-workflow"},
			}})
		}

		assessedAt := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		input := AssessmentInput{
			Finding:        observation.Finding{ID: "finding-property", Repository: "snapcrafters/example"},
			ObservationRef: "scan:property:batch-0001:snapcrafters/example",
			BaseSHA:        "0123456789012345678901234567890123456789",
			Jobs: capturedJobs([]JobEvidence{{
				ID: "42", Name: "build", Conclusion: "failure", Complete: true,
				Lines: []string{"build failed " + secret}, Annotations: []string{},
			}}),
			Complete:   true,
			AssessedAt: assessedAt,
		}

		assessment, err := New(rules, nil).Assess(t.Context(), input)
		if err != nil {
			ht.Fatalf("assess observation: %v", err)
		}

		if assessment.AgentRequired == withRule || assessment.Classification.CreatedAt != assessedAt ||
			assessment.PolicyRevision != PolicyRevision {
			ht.Fatal("assessment agent marker, policy or timestamp is wrong")
		}

		data, err := json.Marshal(assessment)
		if err != nil {
			ht.Fatalf("marshal assessment: %v", err)
		}

		if bytes.Contains(data, []byte(secret)) {
			ht.Fatal("credential survived assessment redaction")
		}

		input.AssessedAt = assessedAt.Add(time.Hour)

		replayed, err := New(rules, nil).Assess(t.Context(), input)
		if err != nil {
			ht.Fatalf("replay assessment: %v", err)
		}

		if replayed.Classification.ID != assessment.Classification.ID {
			ht.Fatal("assessment identity changed when only its timestamp changed")
		}
	})
}
