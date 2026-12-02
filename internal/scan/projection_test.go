package scan

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepositoryBoundsClassificationEvidence(t *testing.T) {
	result := assessedRepository(t)

	evidence := make([]string, 8)
	for index := range evidence {
		evidence[index] = strings.Repeat("x", 2000)
	}

	result.Assessments[0].Classification.Evidence = evidence

	prepared, err := projectRepository(result)
	if err != nil {
		t.Fatalf("project repository evidence: %v", err)
	}

	classification := prepared.Classifications[0]
	if len(classification.Evidence) != operation.MaxClassificationEvidence {
		t.Fatalf("evidence lines = %d, want %d", len(classification.Evidence), operation.MaxClassificationEvidence)
	}

	for _, line := range classification.Evidence {
		if utf8.RuneCountInString(line) > operation.MaxClassificationEvidenceRunes || !operation.IsDiagnostic(line) {
			t.Fatal("evidence line exceeds its budget or is not redacted")
		}
	}
}

func TestBoundedDiagnosticIsRedactedAndBounded(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		input := hegel.Draw(ht, hegel.Text().MaxSize(600)) + secret + strings.Repeat("x", 600)
		bounded := boundedDiagnostic(input, operation.MaxClassificationEvidenceRunes)

		if utf8.RuneCountInString(bounded) > operation.MaxClassificationEvidenceRunes ||
			strings.Contains(bounded, secret) || !operation.IsDiagnostic(bounded) {
			ht.Fatalf("bounded diagnostic failed: runes=%d contains=%t diagnostic=%t bounded=%q", utf8.RuneCountInString(bounded), strings.Contains(bounded, secret), operation.IsDiagnostic(bounded), bounded)
		}
	})
}
