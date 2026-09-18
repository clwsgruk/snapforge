package telemetry

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

	body := response.Body.String()
	for _, wanted := range []string{
		`snapforge_http_requests_total{code="200",method="GET",route="GET /api/v1/health"} 1`,
		`snapforge_github_requests_total{method="GET",result="error"} 1`,
		`snapforge_cycles_total{result="success"} 1`,
		`snapforge_snapshot_items{kind="repositories"} 2`,
	} {
		if !strings.Contains(body, wanted) {
			t.Fatalf("missing metric %q", wanted)
		}
	}
}
