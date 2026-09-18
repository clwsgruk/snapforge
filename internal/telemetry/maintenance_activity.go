package telemetry

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// MaintenanceActivity records process-local maintenance attempts, including retries.
// It does not describe durable queue depth, journal replay, or repository health.
type MaintenanceActivity struct {
	attempts *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inFlight *prometheus.GaugeVec
}

// NewMaintenanceActivity registers bounded maintenance signals in m's registry.
// Call once per registry. A nil metrics collection returns a nil recorder.
func NewMaintenanceActivity(m *Metrics) *MaintenanceActivity {
	if m == nil {
		return nil
	}

	a := &MaintenanceActivity{
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapforge_maintenance_operations_total", Help: "Process-local maintenance operation attempts by phase and result, including retries.",
		}, []string{"phase", "result"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapforge_maintenance_operation_duration_seconds", Help: "Process-local maintenance operation duration in seconds by phase and result.",
		}, []string{"phase", "result"}),
		inFlight: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "snapforge_maintenance_operations_in_flight", Help: "Maintenance operation calls currently active in this process by phase.",
		}, []string{"phase"}),
	}
	m.registry.MustRegister(a.attempts, a.duration, a.inFlight)

	for _, phase := range []string{"discovery", "collection", "publication"} {
		a.inFlight.WithLabelValues(phase)

		for _, result := range []string{"success", "error", "canceled"} {
			a.attempts.WithLabelValues(phase, result)
		}
	}

	return a
}

// MaintenanceStarted records an active local call for a supported phase.
// Pair each accepted call with MaintenanceFinished, even on failure.
func (a *MaintenanceActivity) MaintenanceStarted(phase string) {
	if a != nil && maintenancePhase(phase) {
		a.inFlight.WithLabelValues(phase).Inc()
	}
}

// MaintenanceFinished records an attempt's return, retaining bounded labels.
// A nil error means operation success, including persisted partial observations.
func (a *MaintenanceActivity) MaintenanceFinished(phase string, started time.Time, err error) {
	if a == nil || !maintenancePhase(phase) {
		return
	}

	result := "success"
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		result = "canceled"
	} else if err != nil {
		result = "error"
	}

	a.inFlight.WithLabelValues(phase).Dec()
	a.attempts.WithLabelValues(phase, result).Inc()
	a.duration.WithLabelValues(phase, result).Observe(time.Since(started).Seconds())
}

func maintenancePhase(phase string) bool {
	switch phase {
	case "discovery", "collection", "publication":
		return true
	default:
		return false
	}
}
