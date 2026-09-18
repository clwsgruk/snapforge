// Package telemetry records bounded Prometheus metrics for monitor operations.
package telemetry

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// SnapshotStats contains the bounded item counts recorded after a cycle.
type SnapshotStats struct {
	CollectedAt     time.Time
	Repositories    int
	FailedRuns      int
	InProgressRuns  int
	Classifications int
	Actions         int
	NeedsReview     int
}

// Metrics owns the monitor's Prometheus collectors.
type Metrics struct {
	registry            *prometheus.Registry
	httpRequests        *prometheus.CounterVec
	httpDuration        *prometheus.HistogramVec
	httpInFlight        prometheus.Gauge
	cycles              *prometheus.CounterVec
	cycleDuration       *prometheus.HistogramVec
	cycleRunning        prometheus.Gauge
	lastSuccess         prometheus.Gauge
	snapshotCollectedAt prometheus.Gauge
	snapshotValues      *prometheus.GaugeVec
	githubRequests      *prometheus.CounterVec
	githubDuration      *prometheus.HistogramVec
}

// New returns an independently registered metrics collection.
func New() *Metrics {
	registry := prometheus.NewRegistry()
	m := &Metrics{
		registry: registry,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapforge_http_requests_total", Help: "HTTP requests by route, method, and response status.",
		}, []string{"route", "method", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapforge_http_request_duration_seconds", Help: "HTTP request duration by route and method.",
		}, []string{"route", "method"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapforge_http_requests_in_flight", Help: "HTTP requests currently being served."}),
		cycles: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapforge_cycles_total", Help: "Monitor cycles by result.",
		}, []string{"result"}),
		cycleDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapforge_cycle_duration_seconds", Help: "Monitor cycle duration by result.",
		}, []string{"result"}),
		cycleRunning:        prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapforge_cycle_running", Help: "Whether a monitor cycle is currently running."}),
		lastSuccess:         prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapforge_last_success_unixtime", Help: "Unix timestamp of the last successful monitor cycle."}),
		snapshotCollectedAt: prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapforge_snapshot_collected_unixtime", Help: "Unix timestamp represented by the latest snapshot."}),
		snapshotValues: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "snapforge_snapshot_items", Help: "Counts in the latest snapshot by bounded item kind.",
		}, []string{"kind"}),
		githubRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapforge_github_requests_total", Help: "GitHub operations by method and result.",
		}, []string{"method", "result"}),
		githubDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapforge_github_request_duration_seconds", Help: "GitHub operation duration by method.",
		}, []string{"method"}),
	}
	registry.MustRegister(
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.httpRequests, m.httpDuration, m.httpInFlight,
		m.cycles, m.cycleDuration, m.cycleRunning, m.lastSuccess,
		m.snapshotCollectedAt, m.snapshotValues, m.githubRequests, m.githubDuration,
	)

	for _, result := range []string{"success", "error", "canceled"} {
		m.cycles.WithLabelValues(result)
	}

	for _, kind := range []string{"repositories", "failed_runs", "in_progress_runs", "classifications", "actions", "needs_review"} {
		m.snapshotValues.WithLabelValues(kind)
	}

	return m
}

// Handler returns an HTTP handler that serves this metrics collection.
func (m *Metrics) Handler() http.Handler {
	return promhttp.InstrumentMetricHandler(m.registry, promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{}))
}

// HTTPStarted records the start of an HTTP request.
func (m *Metrics) HTTPStarted() {
	if m != nil {
		m.httpInFlight.Inc()
	}
}

// HTTPFinished records completion of an HTTP request.
func (m *Metrics) HTTPFinished(route, method string, code int, duration time.Duration) {
	if m == nil {
		return
	}

	m.httpInFlight.Dec()
	m.httpRequests.WithLabelValues(route, method, strconv.Itoa(code)).Inc()
	m.httpDuration.WithLabelValues(route, method).Observe(duration.Seconds())
}

// CycleStarted records the start of a caller-owned, nonoverlapping monitor cycle.
// Pair each call with CycleFinished. The running gauge is a boolean, not an
// active-workflow count. Durable maintenance currently schedules independent
// repository scans and does not use this cycle recorder.
func (m *Metrics) CycleStarted() {
	if m != nil {
		m.cycleRunning.Set(1)
	}
}

// CycleFinished records completion and snapshot statistics for a monitor cycle.
// Result must be "success", "error", or "canceled" to keep labels bounded.
// Errors and cancellations retain the prior successful snapshot and timestamp.
// A success with zero CollectedAt updates counts while retaining observation time.
func (m *Metrics) CycleFinished(started time.Time, result string, stats SnapshotStats) {
	if m == nil {
		return
	}

	m.cycleRunning.Set(0)
	m.cycles.WithLabelValues(result).Inc()
	m.cycleDuration.WithLabelValues(result).Observe(time.Since(started).Seconds())

	if result != "success" {
		return
	}

	now := time.Now()
	m.lastSuccess.Set(float64(now.Unix()))

	if !stats.CollectedAt.IsZero() {
		m.snapshotCollectedAt.Set(float64(stats.CollectedAt.Unix()))
	}

	values := map[string]int{
		"repositories": stats.Repositories, "failed_runs": stats.FailedRuns, "in_progress_runs": stats.InProgressRuns,
		"classifications": stats.Classifications, "actions": stats.Actions, "needs_review": stats.NeedsReview,
	}
	for kind, value := range values {
		m.snapshotValues.WithLabelValues(kind).Set(float64(value))
	}
}

// GitHubFinished records completion of a GitHub operation.
func (m *Metrics) GitHubFinished(method string, started time.Time, err error) {
	if m == nil {
		return
	}

	result := "success"
	if err != nil {
		result = "error"
	}

	m.githubRequests.WithLabelValues(method, result).Inc()
	m.githubDuration.WithLabelValues(method).Observe(time.Since(started).Seconds())
}
