package scan

import (
	"strconv"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestScanBoundsSerializedRepository(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		result := assessedRepository(t)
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

		result.Observation["workflows"] = workflows

		redacted, err := redactObservation(result.Observation)
		if err != nil {
			ht.Fatalf("fingerprint generated observation: %v", err)
		}

		result.Observation = redacted

		ref, data, err := prepareScanRepository(result)
		if err != nil || len(data) > operation.MaxRepositoryScanBytes {
			ht.Fatalf("serialized repository size = %d, err = %v", len(data), err)
		}

		repository, err := operation.DecodeScanRepository(data, ref)
		if err != nil {
			ht.Fatalf("decode bounded repository: %v", err)
		}

		if repository.Complete != wantComplete {
			ht.Fatalf("repository complete = %t, want %t for %d workflows", repository.Complete, wantComplete, count)
		}

		if !repository.Complete && repository.Reason == "" {
			ht.Fatal("overflowing repository has no incomplete reason")
		}
	})
}
