package maintenance

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
)

func TestRuntimeStatusDoesNotAttributeChildFailureToMonitorCycle(t *testing.T) {
	finished := time.Date(2026, time.September, 3, 18, 0, 12, 0, time.UTC)
	status := summarizeRuntimeStatus(true, []execution.Projection{
		{
			ID: "remediate:finding-1", Kind: "remediation", Status: "failed", Error: "snap build exited with status 1",
			StartedAt: finished.Add(-time.Second), CompletedAt: finished,
		},
		{
			ID: "repository-scan:snapcrafters-example", Kind: "repository-scan", Status: "succeeded",
			StartedAt: finished.Add(-10 * time.Second), CompletedAt: finished.Add(-5 * time.Second),
		},
	})
	if status.LastCycle != "repository-scan:snapcrafters-example" || status.LastError != "" {
		t.Fatalf("summarizeRuntimeStatus() = %#v, want successful repository scan without child error", status)
	}
	if status.LastFinished != finished.Add(-5*time.Second).Format(time.RFC3339) {
		t.Fatalf("LastFinished = %q, want cycle completion", status.LastFinished)
	}
}

func TestRuntimeStatusReportsLatestCycleFailure(t *testing.T) {
	finished := time.Date(2026, time.September, 3, 18, 0, 12, 0, time.UTC)
	status := summarizeRuntimeStatus(true, []execution.Projection{
		{
			ID: "repository-scan:snapcrafters-example", Kind: "repository-scan", Status: "failed", Error: "collect failed",
			StartedAt: finished.Add(-time.Second), CompletedAt: finished,
		},
	})
	if status.LastCycle != "repository-scan:snapcrafters-example" || status.LastError != "collect failed" {
		t.Fatalf("summarizeRuntimeStatus() = %#v, want latest cycle failure", status)
	}
}
