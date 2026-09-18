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

// Metrics owns the monitor's Prometheus collectors.
type Metrics struct {
	registry       *prometheus.Registry
	httpRequests   *prometheus.CounterVec
	httpDuration   *prometheus.HistogramVec
	httpInFlight   prometheus.Gauge
	githubRequests *prometheus.CounterVec
	githubDuration *prometheus.HistogramVec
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
		m.githubRequests, m.githubDuration,
	)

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
