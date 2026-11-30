package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/triage"
)

func TestCollectBatchRoundTripAndCoverage(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		batch := manifest.Batches[hegel.Draw(ht, hegel.Integers(0, len(manifest.Batches)-1))]
		now := time.Unix(1_800_000_000, 0).UTC()
		service := New(observationGateway{}, nil)
		service.now = func() time.Time { return now }

		result, err := service.CollectBatch(t.Context(), manifest, batch.ID, 2, Options{}, triage.New(triage.Registry(), nil))
		if err != nil {
			ht.Fatalf("collect batch: %v", err)
		}

		if !result.Complete() || !result.matchesRepositories(batch.Repositories) {
			ht.Fatalf("unexpected batch coverage: %#v", result)
		}

		data, err := result.Encode()
		if err != nil {
			ht.Fatalf("encode batch: %v", err)
		}

		decoded, err := DecodeBatchResult(data)
		if err != nil {
			ht.Fatalf("decode batch: %v", err)
		}

		reencoded, err := decoded.Encode()
		if err != nil {
			ht.Fatalf("re-encode batch: %v", err)
		}

		if !bytes.Equal(data, reencoded) {
			ht.Fatal("batch encoding is not deterministic")
		}

		for _, repository := range decoded.Repositories {
			if repository.ObservationRef != observationReference(manifest, batch.ID, repository.Repository) ||
				repository.Findings == nil || !redactionFixedPoint(repository.Observation) {
				ht.Fatalf("invalid repository result for %s", repository.Repository)
			}
		}
	})
}

func TestNormalizeBatchFailureMarksEveryRepositoryIncomplete(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		batch := manifest.Batches[hegel.Draw(ht, hegel.Integers(0, len(manifest.Batches)-1))]
		outcome := hegel.Draw(ht, hegel.SampledFrom([]string{"failure", "cancelled", "skipped"}))
		data := hegel.Draw(ht, hegel.Binary(0, 256))
		now := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0)

		result, err := NormalizeBatchResult(manifest, batch.ID, 3, data, outcome, now)
		if err != nil {
			ht.Fatalf("normalize failed worker: %v", err)
		}

		if result.Complete() || result.Error == "" || !result.matchesRepositories(batch.Repositories) {
			ht.Fatal("failed worker claimed complete or lost expected coverage")
		}

		for _, repository := range result.Repositories {
			if repository.Complete || repository.Error == "" || repository.Findings == nil {
				ht.Fatalf("repository %s was not marked incomplete", repository.Repository)
			}
		}

		if _, err := result.Encode(); err != nil {
			ht.Fatalf("normalized result is invalid: %v", err)
		}
	})
}

func TestNormalizeRejectsSuccessfulResultFromWrongAttempt(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-attempt", FetchedAt: time.Now()},
		"snapcrafters/tokenator", "tokenator.yaml", []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	service := New(observationGateway{}, nil)

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect original attempt: %v", err)
	}

	data, err := result.Encode()
	if err != nil {
		t.Fatalf("encode original attempt: %v", err)
	}

	normalized, err := NormalizeBatchResult(manifest, "batch-0001", 2, data, "success", time.Now())
	if err != nil {
		t.Fatalf("normalize wrong-attempt result: %v", err)
	}

	if normalized.Complete() || normalized.Error == "" || normalized.RunAttempt != 2 {
		t.Fatalf("wrong-attempt result was accepted: %#v", normalized)
	}
}

type incompleteBatchGateway struct{}

func (incompleteBatchGateway) Get(_ context.Context, path string, target any) error {
	if path == "repos/snapcrafters/incomplete" {
		return io.ErrUnexpectedEOF
	}

	if path == "repos/snapcrafters/complete" || path == "repos/snapcrafters/incomplete" {
		return json.Unmarshal([]byte(`{"archived":true}`), target)
	}

	switch {
	case strings.Contains(path, "/actions/workflows?"):
		return json.Unmarshal([]byte(`{"workflows":[]}`), target)
	case strings.Contains(path, "/issues?"), strings.Contains(path, "/pulls?"):
		return json.Unmarshal([]byte(`[]`), target)
	case strings.Contains(path, "/actions/runs?"):
		return json.Unmarshal([]byte(`{"workflow_runs":[]}`), target)
	default:
		return io.ErrUnexpectedEOF
	}
}

func (incompleteBatchGateway) JobLog(context.Context, string, string) (string, error) {
	return "", nil
}

func TestCollectBatchRetainsSuccessfulSiblingWhenOneRepositoryFails(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-coverage", BatchSize: 2, FetchedAt: time.Now()},
		"snapcrafters/tokenator", "tokenator.yaml",
		[]byte("org: snapcrafters\nrepos:\n  - name: complete\n  - name: incomplete\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	service := New(incompleteBatchGateway{}, nil)

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect batch: %v", err)
	}

	if result.Complete() || !result.Repositories[0].Complete || result.Repositories[1].Complete {
		t.Fatalf("unexpected repository coverage: %#v", result.Repositories)
	}

	if _, err := result.Encode(); err != nil {
		t.Fatalf("encode partially complete batch: %v", err)
	}
}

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

func TestDecodeBatchRejectsBoundFieldMutations(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		service := New(observationGateway{}, nil)

		result, err := service.CollectBatch(t.Context(), manifest, manifest.Batches[0].ID, 1, Options{}, triage.New(triage.Registry(), nil))
		if err != nil {
			ht.Fatalf("collect batch: %v", err)
		}

		mutation := hegel.Draw(ht, hegel.Integers(0, 5))
		switch mutation {
		case 0:
			result.SchemaVersion = "changed"
		case 1:
			result.InventoryDigest = "sha256:changed"
		case 2:
			result.RunAttempt = 0
		case 3:
			result.Repositories[0].Findings = nil
		case 4:
			result.Repositories[0].Observation["note"] = "authorization: bearer unredacted-secret"
			delete(result.Repositories[0].Observation, "material_fingerprint")
		case 5:
			result.Repositories[0].Complete = true
			result.Repositories[0].Observation = nil
		}

		data, err := json.Marshal(result)
		if err != nil {
			ht.Fatalf("marshal mutation: %v", err)
		}

		if _, err := DecodeBatchResult(data); !errors.Is(err, ErrInvalidBatch) {
			ht.Fatalf("mutation %d was accepted: %v", mutation, err)
		}
	})
}

func TestNormalizeRejectsInvalidOutcome(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-outcome", FetchedAt: time.Now()},
		"snapcrafters/tokenator", "tokenator.yaml", []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	_, err = NormalizeBatchResult(manifest, "batch-0001", 1, nil, "unexpected", time.Now())
	if !errors.Is(err, ErrInvalidWorkerOutcome) {
		t.Fatalf("normalize error = %v, want invalid worker outcome", err)
	}
}
