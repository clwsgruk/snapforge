package operation

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"hegel.dev/go/hegel"
)

// hostileText mixes arbitrary text with credentials, terminal escapes and
// splitting characters.
func hostileText(ht *hegel.T) string {
	var builder strings.Builder

	for range hegel.Draw(ht, hegel.Integers(0, 4)) {
		switch hegel.Draw(ht, hegel.Integers(0, 3)) {
		case 0:
			builder.WriteString(hegel.Draw(ht, hegel.Text().MaxSize(80)))
		case 1:
			text, _ := drawSecret(ht)
			builder.WriteString(split(ht, text))
		case 2:
			builder.WriteString(hegel.Draw(ht, hegel.SampledFrom([]string{"\x1b[31m", "\x1b]0;title\x07", "\r\n", "\t", "…[truncated]", "[redacted]", "token=", "Bearer "})))
		default:
			builder.WriteString(strings.Repeat(hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(3)), hegel.Draw(ht, hegel.Integers(1, 1200))))
		}
	}

	return builder.String()
}

// TestDiagnosticIsIdempotent checks Diagnostic(Diagnostic(x)) == Diagnostic(x)
// and that IsDiagnostic recognises exactly Diagnostic's fixed points.
func TestDiagnosticIsIdempotent(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		input := hostileText(ht)
		once := Diagnostic(input)

		if Diagnostic(once) != once || !IsDiagnostic(once) {
			ht.Fatalf("Diagnostic(%q) = %q is not a fixed point", input, once)
		}

		if IsDiagnostic(input) != (Diagnostic(input) == input) {
			ht.Fatalf("IsDiagnostic(%q) disagrees with Diagnostic", input)
		}
	})
}

// TestDiagnosticIsBoundedPrintableText checks that the result is valid UTF-8
// within the cap, without terminal escapes, default-ignorable characters or
// control characters other than newline and tab.
func TestDiagnosticIsBoundedPrintableText(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		got := Diagnostic(hostileText(ht))

		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > MaxDiagnosticRunes {
			ht.Fatalf("Diagnostic produced %d runes or invalid UTF-8", utf8.RuneCountInString(got))
		}

		for _, character := range got {
			if character != '\n' && character != '\t' &&
				(unicode.IsControl(character) || defaultIgnorable(character)) {
				ht.Fatalf("Diagnostic left control or default-ignorable character %U in %q", character, got)
			}
		}
	})
}

// TestNoSecretSurvivesDiagnostic checks that a generated credential in its
// usual context, optionally split by format or control characters and
// surrounded by arbitrary text, never appears in the result.
func TestNoSecretSurvivesDiagnostic(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		for shape := 0; shape <= maxSecretShape; shape++ {
			text, secret := drawSecretShapeAt(ht, shape)
			surrounding := hegel.Filter(hegel.Text().MaxSize(60), func(value string) bool {
				return !strings.Contains(value, secret)
			})
			input := hegel.Draw(ht, surrounding) + " " + split(ht, text) + " " + hegel.Draw(ht, surrounding)

			if got := Diagnostic(input); strings.Contains(got, secret) {
				ht.Fatalf("shape %d: Diagnostic(%q) = %q still contains %q", shape, input, got, secret)
			}
		}
	})
}

// TestDiagnosticDeletesSplittersBeforeRedaction checks every splitting
// character explicitly: after deletion, the complete credential is redacted
// exactly as it is without the splitter.
func TestDiagnosticDeletesSplittersBeforeRedaction(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		token := drawToken(ht)
		at := hegel.Draw(ht, hegel.Integers(1, len(token)-1))
		want := Diagnostic(token)

		for _, splitter := range splitters {
			input := token[:at] + splitter + token[at:]
			if got := Diagnostic(input); got != want {
				ht.Fatalf("Diagnostic(%q) = %q, want %q after deleting %q", input, got, want, splitter)
			}
		}
	})
}

// TestDiagnosticStripsTerminalSequences checks that removing terminal control
// sequences cannot leave their printable payload in published diagnostics.
func TestDiagnosticStripsTerminalSequences(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		plain := hegel.Text().Alphabet("abcdefghijklmnopqrstuvwxyz0123456789 .,()").MaxSize(80)
		before := hegel.Draw(ht, plain)
		after := hegel.Draw(ht, plain)

		for _, sequence := range []string{"\x1b[31m", "\x1b[1;2H", "\x1b]0;title\x07", "\x1b]8;;https://example.com\x1b\\"} {
			input := before + sequence + after
			if got, want := Diagnostic(input), Diagnostic(before+after); got != want {
				ht.Fatalf("Diagnostic(%q) = %q, want %q without the terminal sequence", input, got, want)
			}
		}
	})
}

// TestDiagnosticPreservesPlainText checks that redaction does not alter
// ordinary diagnostic prose without credential markers.
func TestDiagnosticPreservesPlainText(t *testing.T) {
	t.Parallel()

	plain := hegel.Filter(hegel.Text().Alphabet("abcdefghijklmnopqrstuvwxyz0123456789 .,()").MaxSize(MaxDiagnosticRunes), func(value string) bool {
		lower := strings.ToLower(value)

		return !strings.Contains(lower, "bearer") && !strings.Contains(lower, "basic") && !strings.Contains(lower, "token")
	})

	hegel.Test(t, func(ht *hegel.T) {
		input := hegel.Draw(ht, plain)
		if got := Diagnostic(input); got != strings.TrimSpace(input) {
			ht.Fatalf("Diagnostic(%q) = %q, want the trimmed input", input, got)
		}
	})
}

// TestRegressionDiagnosticFindings keeps the review reproductions: a header
// whose name was redacted instead of its value (A4), tokens split by a
// zero-width space (R3) or a NUL byte (N2), and a terminal escape immediately
// before a private key.
func TestRegressionDiagnosticFindings(t *testing.T) {
	t.Parallel()

	if got := Diagnostic("Authorization: token 0123456789abcdef0123456789abcdef01234567"); got != "Authorization: [redacted]" {
		t.Errorf("A4: Diagnostic() = %q, want the header name with a redacted value", got)
	}

	for name, input := range map[string]string{
		"R3":                            "push with ghp_abcdefgh\u200bijklmnopqrstuvwxyz0123 failed",
		"N2":                            "push with ghp_abcdefgh\x00ijklmnopqrstuvwxyz0123 failed",
		"terminal-prefixed private key": "\x1b-----BEGIN RSA PRIVATE KEY-----\nijklmnopqrstuvwxyz0123\n-----END RSA PRIVATE KEY-----",
	} {
		if got := Diagnostic(input); strings.Contains(got, "ijklmnop") {
			t.Errorf("%s: Diagnostic(%q) = %q, still contains the token", name, input, got)
		}
	}
}
