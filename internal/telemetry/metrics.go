package telemetry

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type SnapshotStats struct {
	CollectedAt     time.Time
	Repositories    int
	FailedRuns      int
	InProgressRuns  int
	Classifications int
	Actions         int
	NeedsReview     int
}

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

func New() *Metrics {
	registry := prometheus.NewRegistry()
	metrics := &Metrics{
		registry: registry,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapcrafters_monitor_http_requests_total", Help: "HTTP requests by route, method, and response status.",
		}, []string{"route", "method", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapcrafters_monitor_http_request_duration_seconds", Help: "HTTP request duration by route and method.",
		}, []string{"route", "method"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapcrafters_monitor_http_requests_in_flight", Help: "HTTP requests currently being served."}),
		cycles: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapcrafters_monitor_cycles_total", Help: "Monitor cycles by result.",
		}, []string{"result"}),
		cycleDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapcrafters_monitor_cycle_duration_seconds", Help: "Monitor cycle duration by result.",
		}, []string{"result"}),
		cycleRunning:        prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapcrafters_monitor_cycle_running", Help: "Whether a monitor cycle is currently running."}),
		lastSuccess:         prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapcrafters_monitor_last_success_unixtime", Help: "Unix timestamp of the last successful monitor cycle."}),
		snapshotCollectedAt: prometheus.NewGauge(prometheus.GaugeOpts{Name: "snapcrafters_monitor_snapshot_collected_unixtime", Help: "Unix timestamp represented by the latest snapshot."}),
		snapshotValues: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "snapcrafters_monitor_snapshot_items", Help: "Counts in the latest snapshot by bounded item kind.",
		}, []string{"kind"}),
		githubRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "snapcrafters_monitor_github_requests_total", Help: "GitHub operations by method and result.",
		}, []string{"method", "result"}),
		githubDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "snapcrafters_monitor_github_request_duration_seconds", Help: "GitHub operation duration by method.",
		}, []string{"method"}),
	}
	registry.MustRegister(
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		metrics.httpRequests, metrics.httpDuration, metrics.httpInFlight,
		metrics.cycles, metrics.cycleDuration, metrics.cycleRunning, metrics.lastSuccess,
		metrics.snapshotCollectedAt, metrics.snapshotValues, metrics.githubRequests, metrics.githubDuration,
	)
	for _, result := range []string{"success", "error", "canceled"} {
		metrics.cycles.WithLabelValues(result)
	}
	for _, kind := range []string{"repositories", "failed_runs", "in_progress_runs", "classifications", "actions", "needs_review"} {
		metrics.snapshotValues.WithLabelValues(kind)
	}
	return metrics
}

func (metrics *Metrics) Handler() http.Handler {
	return promhttp.InstrumentMetricHandler(metrics.registry, promhttp.HandlerFor(metrics.registry, promhttp.HandlerOpts{}))
}

func (metrics *Metrics) HTTPStarted() {
	if metrics != nil {
		metrics.httpInFlight.Inc()
	}
}

func (metrics *Metrics) HTTPFinished(route, method string, code int, duration time.Duration) {
	if metrics == nil {
		return
	}
	metrics.httpInFlight.Dec()
	metrics.httpRequests.WithLabelValues(route, method, strconv.Itoa(code)).Inc()
	metrics.httpDuration.WithLabelValues(route, method).Observe(duration.Seconds())
}

func (metrics *Metrics) CycleStarted() {
	if metrics != nil {
		metrics.cycleRunning.Set(1)
	}
}

func (metrics *Metrics) CycleFinished(started time.Time, result string, stats SnapshotStats) {
	if metrics == nil {
		return
	}
	metrics.cycleRunning.Set(0)
	metrics.cycles.WithLabelValues(result).Inc()
	metrics.cycleDuration.WithLabelValues(result).Observe(time.Since(started).Seconds())
	if result != "success" {
		return
	}
	now := time.Now()
	metrics.lastSuccess.Set(float64(now.Unix()))
	if !stats.CollectedAt.IsZero() {
		metrics.snapshotCollectedAt.Set(float64(stats.CollectedAt.Unix()))
	}
	values := map[string]int{
		"repositories": stats.Repositories, "failed_runs": stats.FailedRuns, "in_progress_runs": stats.InProgressRuns,
		"classifications": stats.Classifications, "actions": stats.Actions, "needs_review": stats.NeedsReview,
	}
	for kind, value := range values {
		metrics.snapshotValues.WithLabelValues(kind).Set(float64(value))
	}
}

func (metrics *Metrics) GitHubFinished(method string, started time.Time, err error) {
	if metrics == nil {
		return
	}
	result := "success"
	if err != nil {
		result = "error"
	}
	metrics.githubRequests.WithLabelValues(method, result).Inc()
	metrics.githubDuration.WithLabelValues(method).Observe(time.Since(started).Seconds())
}
