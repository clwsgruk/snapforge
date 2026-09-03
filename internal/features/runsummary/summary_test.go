package runsummary

import "testing"

func TestFastPathSummary(t *testing.T) {
	value := Format(map[string]any{"duration_seconds": float64(130), "material_change": false, "cache": map[string]any{"classification_reused": float64(3), "action_plan_reused": float64(2), "remediation_reused": float64(1)}})
	want := "SNAPCRAFTERS_MONITOR_FAST_PATH: no material changes; reused 3 classifications, 2 action plans, 1 remediations; duration 00:02:10"
	if value != want {
		t.Fatalf("want %q got %q", want, value)
	}
}
