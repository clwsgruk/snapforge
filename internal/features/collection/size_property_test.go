package collection

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestBatchEnvelopeSizeFittingMatchesOracle(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		_, result := assessedEnvelopeInput(t)
		workflows := []any{}

		for index := range hegel.Draw(ht, hegel.Integers(0, 180)) {
			nameLength := hegel.Draw(ht, hegel.SampledFrom([]int{0, 10, 100, 500, 1000, 2000}))
			workflows = append(workflows, map[string]any{
				"repo": "snapcrafters/example", "id": index + 1000,
				"name": strings.Repeat("x", nameLength) + strconv.Itoa(index),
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

		projected, err := projectBatchRepository(result.Repositories[0], false)
		if err != nil {
			ht.Fatalf("project generated repository: %v", err)
		}

		wantComplete := repositoryScanSize(projected) <= operation.MaxRepositoryScanBytes

		prepared, err := BuildBatchEnvelope(result, envelopeTestRun(), time.Now())
		if err != nil {
			ht.Fatalf("fit generated batch: %v", err)
		}

		section := prepared.Envelope.ScanBatch
		if err := section.Validate(); err != nil {
			ht.Fatalf("validate fitted batch: %v", err)
		}

		if batchSectionSize(*section) > operation.MaxScanBatchBytes {
			ht.Fatal("fitted batch exceeds its section cap")
		}

		for _, repository := range section.Repositories {
			if repositoryScanSize(repository) > operation.MaxRepositoryScanBytes {
				ht.Fatal("fitted repository exceeds its cap")
			}
		}

		if section.Repositories[0].Complete != wantComplete {
			ht.Fatalf("repository complete = %t, want %t for projected size %d", section.Repositories[0].Complete, wantComplete, repositoryScanSize(projected))
		}

		if !section.Repositories[0].Complete && section.Repositories[0].Reason == "" {
			ht.Fatal("overflowing repository has no incomplete reason")
		}
	})
}
