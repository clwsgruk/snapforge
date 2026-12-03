package databranch

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// Measurement is the newest weekly branch measurement projected into the
// dashboard. Permanent weekly records remain under stats/YYYY/MM/. The flags
// request future archive or rotation work; they never authorize either action.
type Measurement struct {
	MeasuredAt        time.Time         `json:"measured_at"`
	Measure           operation.Measure `json:"measure"`
	SnapshotOverLimit bool              `json:"snapshot_over_limit"`
	HistoryOverLimit  bool              `json:"history_over_limit"`
}

// NewMeasurement derives threshold flags from the typed metrics at occurrence time.
func NewMeasurement(measuredAt time.Time, measure operation.Measure) Measurement {
	return Measurement{
		MeasuredAt: measuredAt.UTC(), Measure: measure,
		SnapshotOverLimit: measure.SnapshotOverThreshold(), HistoryOverLimit: measure.HistoryOverThreshold(),
	}
}
