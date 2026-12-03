package databranch

import "time"

// ScanOverdueAfter is how long the dashboard waits for a completed scan before
// flagging the best-effort schedule as overdue.
const ScanOverdueAfter = 2 * time.Hour

// Schedule describes the monitor workflow's GitHub Actions schedule. GitHub
// may delay or drop scheduled runs, so the dashboard shows Label and an
// overdue flag, never a countdown to the next collection.
type Schedule struct {
	Cron                string `json:"cron"`
	Label               string `json:"label"`
	OverdueAfterSeconds int64  `json:"overdue_after_seconds"`
}

// MonitorSchedule returns the descriptor for monitor.yaml.
func MonitorSchedule() Schedule {
	return Schedule{
		Cron:                "17 * * * *",
		Label:               "hourly at :17 UTC, best effort",
		OverdueAfterSeconds: int64(ScanOverdueAfter / time.Second),
	}
}

// ScanOverdue reports whether no scan has completed within the schedule's
// overdue window before now. Complete and incomplete scans both count as
// completed; a failed or still-running scan does not. A snapshot without any
// completed scan is overdue.
func (d Dashboard) ScanOverdue(now time.Time) bool {
	window := time.Duration(d.Schedule.OverdueAfterSeconds) * time.Second
	if window <= 0 {
		window = ScanOverdueAfter
	}

	return d.LastCompletedScanAt.IsZero() || now.Sub(d.LastCompletedScanAt) > window
}
