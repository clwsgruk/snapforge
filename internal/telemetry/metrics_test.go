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
	metrics.CycleStarted()
	metrics.CycleFinished(started, "success", SnapshotStats{
		CollectedAt: time.Unix(100, 0), Repositories: 2, FailedRuns: 1,
	})

	response := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", response.Code)
	}

	body := response.Body.String()
	for _, wanted := range []string{
		`snapforge_http_requests_total{code="200",method="GET",route="GET /api/v1/health"} 1`,
		`snapforge_github_requests_total{method="GET",result="error"} 1`,
		`snapforge_cycles_total{result="success"} 1`,
		`snapforge_snapshot_items{kind="repositories"} 2`,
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

func TestCycleResultRetainsLastSuccessfulSnapshot(t *testing.T) {
	prior := SnapshotStats{CollectedAt: time.Unix(100, 0), Repositories: 2, FailedRuns: 3, InProgressRuns: 4, Classifications: 5, Actions: 6, NeedsReview: 7}

	next := SnapshotStats{CollectedAt: time.Unix(200, 0), Repositories: 12, FailedRuns: 13, InProgressRuns: 14, Classifications: 15, Actions: 16, NeedsReview: 17}
	for _, tc := range []struct {
		name             string
		result           string
		want             SnapshotStats
		wantSuccessCount float64
	}{
		{name: "success replaces snapshot", result: "success", want: next, wantSuccessCount: 2},
		{name: "error retains snapshot", result: "error", want: prior, wantSuccessCount: 1},
		{name: "canceled retains snapshot", result: "canceled", want: prior, wantSuccessCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metrics := New()
			metrics.CycleStarted()
			metrics.CycleFinished(time.Now().Add(-time.Second), "success", prior)
			previousSuccess := recordedMetric(t, metrics.lastSuccess).GetGauge().GetValue()
			metrics.CycleStarted()

			if got := recordedMetric(t, metrics.cycleRunning).GetGauge().GetValue(); got != 1 {
				t.Errorf("running after start = %v, want 1", got)
			}

			before := time.Now().Unix()
			metrics.CycleFinished(time.Now().Add(-time.Second), tc.result, next)
			after := time.Now().Unix()

			if got := recordedMetric(t, metrics.cycleRunning).GetGauge().GetValue(); got != 0 {
				t.Errorf("running after completion = %v, want 0", got)
			}

			if got := recordedMetric(t, metrics.cycles.WithLabelValues("success")).GetCounter().GetValue(); got != tc.wantSuccessCount {
				t.Errorf("success count = %v, want %v", got, tc.wantSuccessCount)
			}

			wantResultCount := 1.0
			if tc.result == "success" {
				wantResultCount = 2
			}

			if got := recordedMetric(t, metrics.cycles.WithLabelValues(tc.result)).GetCounter().GetValue(); got != wantResultCount {
				t.Errorf("%s count = %v, want %v", tc.result, got, wantResultCount)
			}

			if got := recordedHistogram(t, metrics.cycleDuration.WithLabelValues(tc.result)).GetSampleCount(); got != uint64(wantResultCount) {
				t.Errorf("%s duration samples = %d, want %v", tc.result, got, wantResultCount)
			}

			lastSuccess := recordedMetric(t, metrics.lastSuccess).GetGauge().GetValue()
			if tc.result == "success" {
				if lastSuccess < float64(before) || lastSuccess > float64(after) {
					t.Errorf("last success = %v, want within %d..%d", lastSuccess, before, after)
				}
			} else if lastSuccess != previousSuccess {
				t.Errorf("last success = %v, want retained %v", lastSuccess, previousSuccess)
			}

			if got := recordedMetric(t, metrics.snapshotCollectedAt).GetGauge().GetValue(); got != float64(tc.want.CollectedAt.Unix()) {
				t.Errorf("collected at = %v, want %v", got, tc.want.CollectedAt.Unix())
			}

			for _, item := range []struct {
				kind string
				want int
			}{
				{kind: "repositories", want: tc.want.Repositories},
				{kind: "failed_runs", want: tc.want.FailedRuns},
				{kind: "in_progress_runs", want: tc.want.InProgressRuns},
				{kind: "classifications", want: tc.want.Classifications},
				{kind: "actions", want: tc.want.Actions},
				{kind: "needs_review", want: tc.want.NeedsReview},
			} {
				if got := recordedMetric(t, metrics.snapshotValues.WithLabelValues(item.kind)).GetGauge().GetValue(); got != float64(item.want) {
					t.Errorf("snapshot %s = %v, want %d", item.kind, got, item.want)
				}
			}
		})
	}
}

func TestCycleZeroCollectedAtRetainsObservationTime(t *testing.T) {
	metrics := New()
	metrics.CycleStarted()
	metrics.CycleFinished(time.Now(), "success", SnapshotStats{CollectedAt: time.Unix(100, 0), Repositories: 2})
	metrics.CycleStarted()
	metrics.CycleFinished(time.Now(), "success", SnapshotStats{Repositories: 3})

	if got := recordedMetric(t, metrics.snapshotCollectedAt).GetGauge().GetValue(); got != 100 {
		t.Errorf("collected at = %v, want retained 100", got)
	}

	if got := recordedMetric(t, metrics.snapshotValues.WithLabelValues("repositories")).GetGauge().GetValue(); got != 3 {
		t.Errorf("repositories = %v, want updated 3", got)
	}
}

func TestNilRecorders(t *testing.T) {
	t.Parallel()

	var metrics *Metrics
	metrics.HTTPStarted()
	metrics.HTTPFinished("GET /health", "GET", 200, time.Millisecond)
	metrics.CycleStarted()
	metrics.CycleFinished(time.Now(), "success", SnapshotStats{})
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
