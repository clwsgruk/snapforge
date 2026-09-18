package telemetry

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestMaintenanceAttemptResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		result string
	}{
		{name: "success", result: "success"},
		{name: "failure", err: errFailed, result: "error"},
		{name: "canceled", err: fmt.Errorf("operation: %w", context.Canceled), result: "canceled"},
		{name: "deadline", err: context.DeadlineExceeded, result: "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewMaintenanceActivity(New())
			a.MaintenanceStarted("collection")
			a.MaintenanceFinished("collection", time.Now().Add(-time.Second), tc.err)

			if got := recordedMetric(t, a.attempts.WithLabelValues("collection", tc.result)).GetCounter().GetValue(); got != 1 {
				t.Errorf("attempts=%v, want 1", got)
			}

			duration := recordedHistogram(t, a.duration.WithLabelValues("collection", tc.result))
			if duration.GetSampleCount() != 1 || duration.GetSampleSum() < 1 {
				t.Errorf("duration=%v, want one sample >=1 second", duration)
			}

			if got := recordedMetric(t, a.inFlight.WithLabelValues("collection")).GetGauge().GetValue(); got != 0 {
				t.Errorf("in flight=%v, want 0", got)
			}
		})
	}
}

func TestMaintenanceOverlapAndIndependentRegistries(t *testing.T) {
	a := NewMaintenanceActivity(New())
	assertInFlight := func(want float64) {
		t.Helper()

		if got := recordedMetric(t, a.inFlight.WithLabelValues("collection")).GetGauge().GetValue(); got != want {
			t.Errorf("in flight=%v, want %v", got, want)
		}
	}
	assertInFlight(0)

	started := make(chan struct{}, 2)
	releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
	finished := make(chan struct{}, 2)

	var workers sync.WaitGroup
	// Cleanup releases every worker and joins it even if an assertion fails.
	t.Cleanup(func() {
		for _, release := range releases {
			select {
			case <-release:
			default:
				close(release)
			}
		}

		joined := make(chan struct{})

		go func() {
			workers.Wait()
			close(joined)
		}()

		select {
		case <-joined:
		case <-time.After(5 * time.Second):
			t.Error("workers did not join after release")
		}
	})

	for _, release := range releases {
		workers.Go(func() {
			began := time.Now()

			a.MaintenanceStarted("collection")

			started <- struct{}{}

			<-release
			a.MaintenanceFinished("collection", began, nil)

			finished <- struct{}{}
		})
	}

	for range 2 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not start")
		}
	}

	assertInFlight(2)
	close(releases[0])

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("first worker did not finish")
	}

	assertInFlight(1)
	close(releases[1])

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("second worker did not finish")
	}

	assertInFlight(0)

	if got := recordedMetric(t, a.attempts.WithLabelValues("collection", "success")).GetCounter().GetValue(); got != 2 {
		t.Errorf("attempts = %v, want 2", got)
	}

	independent := NewMaintenanceActivity(New())
	if got := recordedMetric(t, independent.attempts.WithLabelValues("collection", "success")).GetCounter().GetValue(); got != 0 {
		t.Errorf("new process registry attempts = %v, want 0", got)
	}
}

func TestMaintenanceUnknownPhaseAndNilRecorder(t *testing.T) {
	m := New()
	a := NewMaintenanceActivity(m)
	a.MaintenanceStarted("repository-name")
	a.MaintenanceFinished("repository-name", time.Now(), nil)

	families, err := m.registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}

	for _, family := range families {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetValue() == "repository-name" {
					t.Errorf("unbounded phase admitted: %v", metric)
				}
			}
		}
	}

	var absent *MaintenanceActivity
	absent.MaintenanceStarted("collection")
	absent.MaintenanceFinished("collection", time.Now(), nil)

	if NewMaintenanceActivity(nil) != nil {
		t.Error("nil metrics created recorder")
	}
}
