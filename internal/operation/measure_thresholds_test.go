package operation

import "testing"

func TestMeasurementThresholdBoundaries(t *testing.T) {
	const snapshotLimit, historyLimit = 5 << 20, 250 << 20
	for _, tc := range []struct {
		snapshot, history int64
		archive, rotate   bool
	}{
		{snapshotLimit, historyLimit, false, false},
		{snapshotLimit - 1, historyLimit + 1, false, true},
		{snapshotLimit + 1, historyLimit - 1, true, false},
	} {
		measure := Measure{DashboardBytes: tc.snapshot, ReachableHistoryBytes: tc.history}
		if measure.SnapshotOverThreshold() != tc.archive || measure.HistoryOverThreshold() != tc.rotate {
			t.Errorf("wrong review flags for %d snapshot bytes and %d history bytes", tc.snapshot, tc.history)
		}
	}
}
