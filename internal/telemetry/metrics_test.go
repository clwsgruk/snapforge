package telemetry

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

var errFailed = errors.New("failed")

func TestMetricsExposeBoundedServiceSignals(t *testing.T) {
	metrics := New()
	metrics.HTTPStarted()
	metrics.HTTPFinished("GET /api/v1/health", "GET", 200, 10*time.Millisecond)

	started := time.Now().Add(-time.Second)
	metrics.GitHubFinished("GET", started, errFailed)

	response := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", response.Code)
	}

	body := response.Body.String()
	for _, wanted := range []string{
		`snapforge_http_requests_total{code="200",method="GET",route="GET /api/v1/health"} 1`,
		`snapforge_github_requests_total{method="GET",result="error"} 1`,
		`snapforge_http_requests_in_flight 0`,
	} {
		if !strings.Contains(body, wanted) {
			t.Errorf("missing metric %q in response:\n%s", wanted, body)
		}
	}
}

func recordedMetric(t *testing.T, metric prometheus.Metric) *dto.Metric {
	t.Helper()

	value := &dto.Metric{}
	if err := metric.Write(value); err != nil {
		t.Fatalf("read metric: %v", err)
	}

	return value
}

func TestGitHubFinishedResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		result string
	}{
		{name: "success", result: "success"},
		{name: "error", err: errFailed, result: "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metrics := New()
			metrics.GitHubFinished("GET", time.Now().Add(-time.Second), tc.err)

			count := recordedMetric(t, metrics.githubRequests.WithLabelValues("GET", tc.result)).GetCounter().GetValue()
			if count != 1 {
				t.Errorf("%s count = %v, want 1", tc.result, count)
			}

			duration := recordedHistogram(t, metrics.githubDuration.WithLabelValues("GET"))
			if duration.GetSampleCount() != 1 {
				t.Errorf("duration samples = %d, want 1", duration.GetSampleCount())
			}

			if duration.GetSampleSum() < 1 {
				t.Errorf("duration sum = %v, want at least one second", duration.GetSampleSum())
			}
		})
	}
}

func TestHTTPInFlightLifecycle(t *testing.T) {
	metrics := New()
	metrics.HTTPStarted()
	metrics.HTTPStarted()

	if got := recordedMetric(t, metrics.httpInFlight).GetGauge().GetValue(); got != 2 {
		t.Errorf("in flight after two starts = %v, want 2", got)
	}

	metrics.HTTPFinished("GET /api/v1/health", "GET", 200, time.Millisecond)

	if got := recordedMetric(t, metrics.httpInFlight).GetGauge().GetValue(); got != 1 {
		t.Errorf("in flight after first completion = %v, want 1", got)
	}

	metrics.HTTPFinished("GET /api/v1/health", "GET", 503, time.Millisecond)

	if got := recordedMetric(t, metrics.httpInFlight).GetGauge().GetValue(); got != 0 {
		t.Errorf("in flight after both completions = %v, want 0", got)
	}

	for _, code := range []string{"200", "503"} {
		if got := recordedMetric(t, metrics.httpRequests.WithLabelValues("GET /api/v1/health", "GET", code)).GetCounter().GetValue(); got != 1 {
			t.Errorf("HTTP %s count = %v, want 1", code, got)
		}
	}

	if got := recordedHistogram(t, metrics.httpDuration.WithLabelValues("GET /api/v1/health", "GET")).GetSampleCount(); got != 2 {
		t.Errorf("HTTP duration samples = %d, want 2", got)
	}

	independent := New()
	if got := recordedMetric(t, independent.httpInFlight).GetGauge().GetValue(); got != 0 {
		t.Errorf("independent registry in flight = %v, want 0", got)
	}
}

func TestNilRecorders(t *testing.T) {
	t.Parallel()

	var metrics *Metrics
	metrics.HTTPStarted()
	metrics.HTTPFinished("GET /health", "GET", 200, time.Millisecond)
	metrics.GitHubFinished("GET", time.Now(), nil)
}

func recordedHistogram(t *testing.T, observer prometheus.Observer) *dto.Histogram {
	t.Helper()

	metric, ok := observer.(prometheus.Metric)
	if !ok {
		t.Fatalf("observer %T does not expose a metric", observer)
	}

	return recordedMetric(t, metric).GetHistogram()
}
