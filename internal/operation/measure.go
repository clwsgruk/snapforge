package operation

// MaxMeasureBytes bounds the JSON encoding of a measure section independently
// of the enclosing envelope's limit. The section deliberately has no text or
// collection fields, so there is no free-form content to redact or truncate.
const MaxMeasureBytes = 1024

// Measure is the typed body of a successful measure envelope. All counts,
// sizes and durations are non-negative. SnapshotFetchMilliseconds measures the
// pinned-SHA dashboard.json fetch, not browser polling or collection time.
type Measure struct {
	TreeBytes                 int64 `json:"tree_bytes"`
	DashboardBytes            int64 `json:"dashboard_bytes"`
	ReachableHistoryBytes     int64 `json:"reachable_history_bytes"`
	WeeklyGrowthBytes         int64 `json:"weekly_growth_bytes"`
	FileCount                 int64 `json:"file_count"`
	CommitCount               int64 `json:"commit_count"`
	SnapshotFetchMilliseconds int64 `json:"snapshot_fetch_ms"`
}
