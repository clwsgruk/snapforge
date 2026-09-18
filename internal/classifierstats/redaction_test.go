package classifierstats

import (
	"strings"
	"testing"
)

func TestDisplayRedactionPreservesDiagnosticContext(t *testing.T) {
	input := `{"lines":["curl https://user:password@example.com/builds/42?token=abcdef failed", "Authorization: Bearer secret-value", "API_KEY=hidden timeout"],"line_sources":[{"line":42,"segment":1}]}`

	clean, changed, err := RedactJSON([]byte(input))
	if err != nil || !changed {
		t.Fatalf("redact input: changed=%t, error=%v", changed, err)
	}

	for _, secret := range []string{"user:password", "abcdef", "secret-value", "hidden"} {
		if strings.Contains(string(clean), secret) {
			t.Errorf("display retained secret %q: %s", secret, clean)
		}
	}

	for _, context := range []string{"example.com/builds/42", "timeout", `"line":42`, `"segment":1`} {
		if !strings.Contains(string(clean), context) {
			t.Errorf("redaction removed diagnostic context %q: %s", context, clean)
		}
	}
}
