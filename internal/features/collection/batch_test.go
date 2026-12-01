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
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// observationGateway supplies a complete observation for an archived repository.
type observationGateway struct{}

func (observationGateway) Get(_ context.Context, _ string, target any) error {
	return json.Unmarshal([]byte(`{"archived":true}`), target)
}

func (observationGateway) JobLog(context.Context, string, string) (string, error) {
	return "", nil
}

func TestCollectBatchRoundTripAndCoverage(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		batch := manifest.Batches[hegel.Draw(ht, hegel.Integers(0, len(manifest.Batches)-1))]
		now := time.Unix(1_800_000_000, 0).UTC()
		service := New(observationGateway{})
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

	service := New(incompleteBatchGateway{})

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
			"typed_maps":    []map[string]any{{"check_run_url": "https://api.github.com/repos/example?token=" + secret}},
			"typed_strings": []string{"log credential " + secret},
			"typed_jobs":    []snapshot.JobEvidence{{ID: "1", Lines: []string{"log credential " + secret}}},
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
		service := New(observationGateway{})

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
