package databranch

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestLatestMeasurementRoundTripAndValidation(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		_, dashboard := readDashboardFixture(t)
		measure := operation.Measure{
			HeadSHA:   hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true)),
			TreeBytes: hegel.Draw(ht, hegel.Integers[int64](0, 1<<30)), DashboardBytes: hegel.Draw(ht, hegel.Integers[int64](0, 1<<30)),
			ReachableHistoryBytes: hegel.Draw(ht, hegel.Integers[int64](0, 1<<40)), WeeklyGrowthBytes: hegel.Draw(ht, hegel.Integers[int64](0, 1<<30)),
			FileCount: hegel.Draw(ht, hegel.Integers[int64](0, 1<<20)), CommitCount: hegel.Draw(ht, hegel.Integers[int64](0, 1<<20)),
			SnapshotFetchMilliseconds: hegel.Draw(ht, hegel.Integers[int64](0, 60_000)),
		}
		projected := NewMeasurement(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), measure)
		dashboard.LatestMeasurement = &projected

		data, err := dashboard.Encode()
		if err != nil {
			ht.Fatalf("Encode(): %v", err)
		}

		decoded, err := DecodeDashboard(data)
		if err != nil || decoded.LatestMeasurement == nil || decoded.LatestMeasurement.Measure != measure {
			ht.Fatalf("latest measurement did not round trip: %+v, %v", decoded.LatestMeasurement, err)
		}

		mutation := hegel.Draw(ht, hegel.Integers(0, 2))
		invalid := projected

		switch mutation {
		case 0:
			invalid.MeasuredAt = time.Time{}
		case 1:
			invalid.SnapshotOverLimit = !invalid.SnapshotOverLimit
		case 2:
			invalid.Measure.WeeklyGrowthBytes = -1
		}

		dashboard.LatestMeasurement = &invalid
		if _, err := dashboard.Encode(); err == nil {
			ht.Fatalf("invalid measurement mutation %d was accepted", mutation)
		}
	})
}
