package scan

import (
	"bytes"
	"encoding/json"
	"maps"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"hegel.dev/go/hegel"
)

func TestObservationRedactionRemovesCredentialsAtAnyDepth(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		observation := map[string]any{
			"collected_at": "2026-11-30T12:00:00Z",
			"note":         "credential " + secret,
			"nested": []any{map[string]any{
				"authorization": secret,
				"html_url":      "https://x-access-token:" + secret + "@github.com/snapcrafters/example",
			}},
			"typed_maps":    []map[string]any{{"check_run_url": "https://api.github.com/repos/example?token=" + secret}},
			"typed_strings": []string{"log credential " + secret},
			"typed_jobs":    []databranch.JobEvidence{{ID: "1", Lines: []string{"log credential " + secret}}},
		}

		redacted, err := redactObservation(observation)
		if err != nil {
			ht.Fatalf("redact observation: %v", err)
		}

		data, err := json.Marshal(redacted)
		if err != nil {
			ht.Fatalf("marshal redacted observation: %v", err)
		}

		if bytes.Contains(data, []byte(secret)) {
			ht.Fatal("credential survived observation redaction")
		}

		if !redactionFixedPoint(redacted) {
			ht.Fatal("redacted observation is not a fixed point with a valid fingerprint")
		}
	})
}

func TestObservationRedactionRemovesPrivateKeyAcrossLogLines(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9+/=]{16,80}`, true))
		keyType := hegel.Draw(ht, hegel.SampledFrom([]string{"RSA", "EC", "OPENSSH", "PGP"}))
		observation := map[string]any{"log_lines": []any{
			"before",
			"-----BEGIN " + keyType + " PRIVATE KEY-----",
			secret,
			"-----END " + keyType + " PRIVATE KEY-----",
			"after",
		}}

		redacted, err := redactObservation(observation)
		if err != nil {
			ht.Fatalf("redact split private key: %v", err)
		}

		data, err := json.Marshal(redacted)
		if err != nil {
			ht.Fatalf("marshal split private key redaction: %v", err)
		}

		if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("PRIVATE KEY-----")) {
			ht.Fatal("split private key material or its delimiters survived redaction")
		}
	})
}

func TestObservationRedactionRemovesOrphanPrivateKeySuffix(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9+/=]{16,80}`, true))
		keyType := hegel.Draw(ht, hegel.SampledFrom([]string{"RSA", "EC", "OPENSSH", "PGP"}))
		observation := map[string]any{"log_lines": []any{
			"excerpt prefix", secret,
			"-----END " + keyType + " PRIVATE KEY-----",
			"after",
		}}

		redacted, err := redactObservation(observation)
		if err != nil {
			ht.Fatalf("redact orphan private key suffix: %v", err)
		}

		data, err := json.Marshal(redacted)
		if err != nil {
			ht.Fatalf("marshal orphan private key redaction: %v", err)
		}

		if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("excerpt prefix")) ||
			bytes.Contains(data, []byte("PRIVATE KEY-----")) {
			ht.Fatal("orphan private-key body, prefix or delimiter survived redaction")
		}

		lines, ok := redacted["log_lines"].([]any)
		if !ok || len(lines) != 4 || lines[3] != "after" {
			ht.Fatal("redaction did not retain the line after the orphan END")
		}
	})
}

func redactionFixedPoint(observed map[string]any) bool {
	original, err := json.Marshal(observed)
	if err != nil {
		return false
	}

	redacted, err := redactObservation(maps.Clone(observed))
	if err != nil {
		return false
	}

	canonical, err := json.Marshal(redacted)

	return err == nil && bytes.Equal(original, canonical)
}
