package collection

import (
	"strings"
	"testing"
)

func TestRenderDiagnosticRedactsSecretsURLsAndControls(t *testing.T) {
	input := "\x1b[31mboom\x1b[0m https://user:token@example.com/path Authorization: Bearer abc123 api_key=secret-value\x00"

	output := renderDiagnostic(input)
	for _, secret := range []string{"abc123", "secret-value", "user:token@example.com"} {
		if strings.Contains(output, secret) {
			t.Fatalf("secret %q in %q", secret, output)
		}
	}

	if strings.Contains(output, "\x1b") || strings.ContainsRune(output, '\x00') {
		t.Fatalf("unsafe output %q", output)
	}
}

func TestRenderDiagnosticIsBounded(t *testing.T) {
	output := renderDiagnostic(strings.Repeat("x", 2000))
	if len([]rune(output)) != diagnosticLimit || !strings.HasSuffix(output, truncationMarker) {
		t.Fatalf("length=%d suffix=%q", len([]rune(output)), output[len(output)-20:])
	}
}
