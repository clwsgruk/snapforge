package scan

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepositoryBoundsClassificationEvidence(t *testing.T) {
	result := assessedRepository(t)

	const (
		limit  = operation.MaxClassificationEvidenceRunes
		marker = "…[truncated]"
	)

	result.Assessments[0].Classification.Evidence = []string{
		strings.Repeat("α", limit-1), strings.Repeat("β", limit), strings.Repeat("γ", limit+1),
		"last retained", "must be omitted",
	}

	prepared, err := projectRepository(result)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		strings.Repeat("α", limit-1), strings.Repeat("β", limit),
		strings.Repeat("γ", limit-utf8.RuneCountInString(marker)) + marker, "last retained",
	}
	if got := prepared.Classifications[0].Evidence; !slices.Equal(got, want) {
		t.Fatalf("unexpected published evidence %q", got)
	}
}

func TestBoundedDiagnosticRedactsBeforeTruncating(t *testing.T) {
	const (
		limit  = operation.MaxClassificationEvidenceRunes
		marker = "…[truncated]"
	)

	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		n := hegel.Draw(ht, hegel.Integers(0, limit+1))
		prefix := strings.Repeat("π", n)

		want := prefix + "[redacted] end"
		if utf8.RuneCountInString(want) > limit {
			want = string([]rune(want)[:limit-utf8.RuneCountInString(marker)]) + marker
		}

		got := boundedDiagnostic(prefix+secret+" end", limit)
		if got != want || boundedDiagnostic(got, limit) != got || !operation.IsDiagnostic(got) {
			ht.Fatalf("diagnostic with %d prefix runes=%q, want %q", n, got, want)
		}
	}, hegel.WithTestCases(1000))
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
