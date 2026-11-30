package main

import (
	"context"
	"errors"
	"testing"

	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
)

func TestObservationMetricsSourceAdaptsAuthoritativeState(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open adapter fixture metadata: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close adapter fixture metadata: %v", err)
		}
	})

	if _, err = store.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{"collected_at": "2026-09-18T00:00:00Z", "repositories": []string{"alpha", "missing"}}); err != nil {
		t.Fatalf("save adapter fixture inventory: %v", err)
	}

	ref, err := store.CreateDocument(t.Context(), "repository_observation", "alpha", map[string]any{"collected_at": "2026-09-17T00:00:00Z", "collector_errors": []any{map[string]any{"message": "partial"}}})
	if err != nil {
		t.Fatalf("create adapter fixture observation: %v", err)
	}

	if err = store.CacheDocument(t.Context(), "repository-observation", "alpha", ref); err != nil {
		t.Fatalf("publish adapter fixture cache: %v", err)
	}

	authoritative, err := store.ObservationMetrics(t.Context())
	if err != nil {
		t.Fatalf("read authoritative state sample: %v", err)
	}

	source := observationMetricsSource{store: store}

	got, err := source.ObservationSample(t.Context())
	if err != nil {
		t.Fatalf("adapt observation sample: %v", err)
	}

	want := telemetry.ObservationSample{
		InventoryAvailable: true, Monitored: 2, Observed: 1, Missing: 1, Partial: 1,
		InventoryCollectedAt: authoritative.InventoryCollectedAt, OldestCollectedAt: authoritative.OldestCollectedAt, NewestCollectedAt: authoritative.NewestCollectedAt,
	}
	if got != want {
		t.Errorf("adapted=%+v; want%+v", got, want)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	got, err = source.ObservationSample(ctx)
	if !errors.Is(err, context.Canceled) || got != (telemetry.ObservationSample{}) {
		t.Errorf("canceled source=%+v,error=%v", got, err)
	}
}
