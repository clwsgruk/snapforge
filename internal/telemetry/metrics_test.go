package telemetry

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsExposeBoundedServiceSignals(t *testing.T) {
	metrics := New()
	metrics.HTTPStarted()
	metrics.HTTPFinished("GET /api/v1/health", "GET", 200, 10*time.Millisecond)
	started := time.Now().Add(-time.Second)
	metrics.GitHubFinished("GET", started, errors.New("failed"))
	metrics.CycleStarted()
	metrics.CycleFinished(started, "success", SnapshotStats{
		CollectedAt: time.Unix(100, 0), Repositories: 2, FailedRuns: 1,
	})

	response := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	body := response.Body.String()
	for _, wanted := range []string{
		`snapcrafters_monitor_http_requests_total{code="200",method="GET",route="GET /api/v1/health"} 1`,
		`snapcrafters_monitor_github_requests_total{method="GET",result="error"} 1`,
		`snapcrafters_monitor_cycles_total{result="success"} 1`,
		`snapcrafters_monitor_snapshot_items{kind="repositories"} 2`,
	} {
		if !strings.Contains(body, wanted) {
			t.Fatalf("missing metric %q", wanted)
		}
	}
}
