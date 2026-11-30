package collection

import (
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/triage"
)

func TestBatchRejectsObservationPredatingStart(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := drawManifest(ht)
		now := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
		service := New(observationGateway{}, nil)
		service.now = func() time.Time { return now }

		result, err := service.CollectBatch(t.Context(), manifest, manifest.Batches[0].ID, 1, Options{}, triage.New(triage.Registry(), nil))
		if err != nil {
			ht.Fatalf("collect timestamp batch: %v", err)
		}

		delta := time.Duration(hegel.Draw(ht, hegel.Integers(-2, 2))) * time.Second
		collectedAt := result.Repositories[0].CollectedAt
		result.StartedAt = collectedAt.Add(delta)
		result.CompletedAt = result.StartedAt

		err = result.Validate()
		if (delta > 0) != (err != nil) {
			ht.Fatalf("Validate() error = %v for collection-start delta %s", err, delta)
		}
	})
}
