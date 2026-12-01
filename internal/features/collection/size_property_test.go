package collection

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestBatchEnvelopeBoundsSerializedRepository(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		_, result := assessedEnvelopeInput(t)
		workflows := []any{}
		wantComplete := hegel.Draw(ht, hegel.Booleans())

		count := hegel.Draw(ht, hegel.Integers(1, 5))
		if !wantComplete {
			count = hegel.Draw(ht, hegel.Integers(26, 35))
		}

		// Each name alone is 1,000 bytes before JSON keys or other fields.
		for index := range count {
			workflows = append(workflows, map[string]any{
				"repo": "snapcrafters/example", "id": index + 1000,
				"name": strings.Repeat("x", 1000) + strconv.Itoa(index),
				"path": ".github/workflows/release.yml", "state": "active",
				"html_url": "https://github.com/snapcrafters/example/actions/workflows/release.yml",
			})
		}

		result.Repositories[0].Observation["workflows"] = workflows

		redacted, err := redactObservation(result.Repositories[0].Observation)
		if err != nil {
			ht.Fatalf("fingerprint generated observation: %v", err)
		}

		result.Repositories[0].Observation = redacted

		prepared, err := BuildBatchEnvelope(result, envelopeTestRun(), time.Now())
		if err != nil {
			ht.Fatalf("fit generated batch: %v", err)
		}

		section := prepared.Envelope.ScanBatch
		repository := section.Repositories[0]

		batchJSON, err := json.Marshal(section)
		if err != nil || len(batchJSON) > operation.MaxScanBatchBytes {
			ht.Fatalf("serialized batch size = %d, err = %v", len(batchJSON), err)
		}

		repositoryJSON, err := json.Marshal(repository)
		if err != nil || len(repositoryJSON) > operation.MaxRepositoryScanBytes {
			ht.Fatalf("serialized repository size = %d, err = %v", len(repositoryJSON), err)
		}

		if repository.Complete != wantComplete {
			ht.Fatalf("repository complete = %t, want %t for %d workflows", repository.Complete, wantComplete, count)
		}

		if !section.Repositories[0].Complete && section.Repositories[0].Reason == "" {
			ht.Fatal("overflowing repository has no incomplete reason")
		}
	})
}
