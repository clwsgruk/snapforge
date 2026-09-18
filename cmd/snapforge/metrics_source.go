package main

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
)

// observationMetricsSource adapts state coverage to the telemetry-owned contract.
type observationMetricsSource struct{ store *state.Store }

func (s observationMetricsSource) ObservationSample(ctx context.Context) (telemetry.ObservationSample, error) {
	sample, err := s.store.ObservationMetrics(ctx)
	if err != nil {
		return telemetry.ObservationSample{}, err
	}

	return telemetry.ObservationSample{
		InventoryAvailable:   sample.InventoryAvailable,
		Monitored:            sample.Monitored,
		Observed:             sample.Observed,
		Missing:              sample.Missing,
		Partial:              sample.Partial,
		InventoryCollectedAt: sample.InventoryCollectedAt,
		OldestCollectedAt:    sample.OldestCollectedAt,
		NewestCollectedAt:    sample.NewestCollectedAt,
	}, nil
}
