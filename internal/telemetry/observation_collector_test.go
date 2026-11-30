package telemetry

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
)

type observationSourceFunc func(context.Context) (ObservationSample, error)

func (f observationSourceFunc) ObservationSample(ctx context.Context) (ObservationSample, error) {
	return f(ctx)
}

type observationGather struct {
	families []*dto.MetricFamily
	err      error
}

func observationValues(t *testing.T, result observationGather) map[string]float64 {
	t.Helper()

	if result.err != nil {
		t.Fatalf("gather observations: %v", result.err)
	}

	values := map[string]float64{}

	for _, family := range result.families {
		if !strings.HasPrefix(family.GetName(), "snapforge_observation_") {
			continue
		}

		for _, metric := range family.GetMetric() {
			var key strings.Builder
			key.WriteString(family.GetName())

			for _, label := range metric.GetLabel() {
				if label.GetName() != "state" {
					t.Errorf("unexpected label %v", label)
				}

				key.WriteString("/")
				key.WriteString(label.GetValue())
			}

			values[key.String()] = metric.GetGauge().GetValue()
		}
	}

	return values
}

func gatherObservations(t *testing.T, m *Metrics) map[string]float64 {
	t.Helper()

	families, err := m.registry.Gather()

	return observationValues(t, observationGather{families: families, err: err})
}

func assertFailedObservationSample(t *testing.T, values map[string]float64) {
	t.Helper()

	success, exists := values["snapforge_observation_sample_success"]
	if len(values) != 1 || !exists || success != 0 {
		t.Fatalf("failed sample metrics=%v; want sample_success=0 only", values)
	}
}

func TestObservationCollectorDictionaryAndAbsence(t *testing.T) {
	const base = "snapforge_observation_"

	for _, tc := range []struct {
		name          string
		sample        ObservationSample
		err           error
		wantSize      int
		wantAvailable float64
		wantMonitored float64
		wantObserved  float64
		wantMissing   float64
		wantPartial   float64
		inventoryTime bool
		observedTimes bool
	}{
		{name: "missing inventory", wantSize: 7},
		{
			name: "existing empty inventory",
			sample: ObservationSample{
				InventoryAvailable:   true,
				InventoryCollectedAt: time.Unix(100, 0),
			},
			wantSize:      8,
			wantAvailable: 1,
			inventoryTime: true,
		},
		{
			name: "mixed coverage",
			sample: ObservationSample{
				InventoryAvailable:   true,
				Monitored:            3,
				Observed:             2,
				Missing:              1,
				Partial:              1,
				InventoryCollectedAt: time.Unix(100, 0),
				OldestCollectedAt:    time.Unix(101, 0),
				NewestCollectedAt:    time.Unix(102, 500*time.Millisecond.Nanoseconds()),
			},
			wantSize:      10,
			wantAvailable: 1,
			wantMonitored: 3,
			wantObserved:  2,
			wantMissing:   1,
			wantPartial:   1,
			inventoryTime: true,
			observedTimes: true,
		},
		{name: "read failure", err: errFailed, wantSize: 1},
		{name: "canceled source", err: context.Canceled, wantSize: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			calls := 0

			NewObservationCollector(m, observationSourceFunc(func(ctx context.Context) (ObservationSample, error) {
				calls++

				if _, ok := ctx.Deadline(); !ok {
					t.Error("source deadline missing")
				}

				return tc.sample, tc.err
			}))

			if calls != 0 {
				t.Fatal("constructor read source")
			}

			before := time.Now().Unix()
			values := gatherObservations(t, m)
			after := time.Now().Unix()

			if calls != 1 || len(values) != tc.wantSize {
				t.Fatalf("calls=%d metrics=%v; want1 call,%d metrics", calls, values, tc.wantSize)
			}

			if tc.err != nil {
				assertFailedObservationSample(t, values)

				return
			}

			for _, expected := range []struct {
				name  string
				value float64
			}{
				{name: "sample_success", value: 1},
				{name: "inventory_available", value: tc.wantAvailable},
				{name: "repositories/monitored", value: tc.wantMonitored},
				{name: "repositories/observed", value: tc.wantObserved},
				{name: "repositories/missing", value: tc.wantMissing},
				{name: "repositories/partial", value: tc.wantPartial},
			} {
				if got := values[base+expected.name]; got != expected.value {
					t.Errorf("%s=%v; want%v", expected.name, got, expected.value)
				}
			}

			if sampled := values[base+"sample_unixtime"]; sampled < float64(before) || sampled > float64(after) {
				t.Errorf("sample time=%v, want between%d/%d", sampled, before, after)
			}

			if inventory, ok := values[base+"inventory_collected_unixtime"]; ok != tc.inventoryTime || ok && inventory != 100 {
				t.Errorf("inventory time=%v,present=%v", inventory, ok)
			}

			for _, expected := range []struct {
				name  string
				value float64
			}{{name: "oldest_collected_unixtime", value: 101}, {name: "newest_collected_unixtime", value: 102.5}} {
				value, ok := values[base+expected.name]
				if ok != tc.observedTimes || ok && value != expected.value {
					t.Errorf("%s=%v,present=%v", expected.name, value, ok)
				}
			}
		})
	}
}

func TestObservationCollectorFailureAndRecoveryDoNotRetainGauges(t *testing.T) {
	m := New()
	failed := false

	NewObservationCollector(m, observationSourceFunc(func(context.Context) (ObservationSample, error) {
		if failed {
			return ObservationSample{}, errFailed
		}

		return ObservationSample{
			InventoryAvailable:   true,
			Monitored:            1,
			Missing:              1,
			InventoryCollectedAt: time.Unix(100, 0),
		}, nil
	}))

	if values := gatherObservations(t, m); values["snapforge_observation_repositories/monitored"] != 1 {
		t.Fatalf("successful sample metrics=%v", values)
	}

	failed = true

	if values := gatherObservations(t, m); len(values) != 1 || values["snapforge_observation_sample_success"] != 0 {
		t.Fatalf("failed sample retained gauges: %v", values)
	}

	failed = false

	if values := gatherObservations(t, m); values["snapforge_observation_sample_success"] != 1 || values["snapforge_observation_inventory_available"] != 1 {
		t.Fatalf("recovered sample=%v", values)
	}
}

func TestObservationCollectorCooperativeCancellation(t *testing.T) {
	m := New()
	release := make(chan struct{})
	c := NewObservationCollector(m, observationSourceFunc(func(ctx context.Context) (ObservationSample, error) {
		select {
		case <-ctx.Done():
			return ObservationSample{}, ctx.Err()
		case <-release:
			return ObservationSample{}, context.Canceled
		}
	}))
	c.budget = 20 * time.Millisecond
	result := make(chan observationGather, 1)
	done := make(chan struct{})

	t.Cleanup(func() {
		close(release)

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("canceled scrape did not join")
		}
	})

	go func() {
		defer close(done)

		families, err := m.registry.Gather()
		result <- observationGather{families: families, err: err}
	}()

	select {
	case gathered := <-result:
		assertFailedObservationSample(t, observationValues(t, gathered))
	case <-time.After(2 * time.Second):
		t.Fatal("source context deadline did not terminate scrape")
	}
}

func TestObservationCollectorQueueBudgetLateReturnAndIndependentRegistries(t *testing.T) {
	m := New()
	started, release := make(chan struct{}), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })

	var calls atomic.Int32

	c := NewObservationCollector(m, observationSourceFunc(func(ctx context.Context) (ObservationSample, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			<-ctx.Done()
		}

		return ObservationSample{InventoryAvailable: true}, nil
	}))
	c.budget = 80 * time.Millisecond
	first := make(chan observationGather, 1)
	firstDone := make(chan struct{})
	queuedDone := make(chan struct{})
	queuedStarted := false

	t.Cleanup(func() {
		releaseOnce()

		select {
		case <-firstDone:
		case <-time.After(5 * time.Second):
			t.Error("first scrape did not join")
		}

		if queuedStarted {
			select {
			case <-queuedDone:
			case <-time.After(5 * time.Second):
				t.Error("queued scrape did not join")
			}
		}
	})

	go func() {
		defer close(firstDone)

		families, err := m.registry.Gather()
		first <- observationGather{families: families, err: err}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first source did not start")
	}
	// Another registry must collect while this collector's source still owns its lock.
	independent := New()
	NewObservationCollector(independent, observationSourceFunc(func(context.Context) (ObservationSample, error) { return ObservationSample{}, nil }))

	if values := gatherObservations(t, independent); values["snapforge_observation_sample_success"] != 1 {
		t.Fatalf("successful sample metrics=%v", values)
	}

	queuedResult := make(chan observationGather, 1)
	queuedStarted = true

	go func() {
		defer close(queuedDone)

		families, err := m.registry.Gather()
		queuedResult <- observationGather{families: families, err: err}
	}()

	select {
	case result := <-queuedResult:
		assertFailedObservationSample(t, observationValues(t, result))

		if calls.Load() != 1 {
			t.Fatalf("queued source calls=%d; want1 without overlap", calls.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queue acquisition did not honor sample budget")
	}

	releaseOnce()

	select {
	case result := <-first:
		values := observationValues(t, result)
		if len(values) != 1 || values["snapforge_observation_sample_success"] != 0 {
			t.Fatalf("late nil-error sample accepted: %v", values)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("released scrape did not return")
	}

	recovered := gatherObservations(t, m)
	if recovered["snapforge_observation_sample_success"] != 1 || recovered["snapforge_observation_inventory_available"] != 1 || calls.Load() != 2 {
		t.Errorf("after ownership release=%v,calls=%d", recovered, calls.Load())
	}
}

func TestObservationCollectorNilSourceFailsWithoutPanic(t *testing.T) {
	m := New()
	NewObservationCollector(m, nil)

	if values := gatherObservations(t, m); len(values) != 1 || values["snapforge_observation_sample_success"] != 0 {
		t.Error(values)
	}
}

// Keep wrapped cancellation classification explicit at the source boundary.
func TestObservationCollectorWrappedDeadlineFails(t *testing.T) {
	m := New()
	NewObservationCollector(m, observationSourceFunc(func(context.Context) (ObservationSample, error) {
		return ObservationSample{}, errors.Join(errFailed, context.DeadlineExceeded)
	}))

	if values := gatherObservations(t, m); len(values) != 1 || values["snapforge_observation_sample_success"] != 0 {
		t.Error(values)
	}
}
