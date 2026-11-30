package operation

const (
	// SnapshotThresholdBytes triggers planning for an archive and checkpoint,
	// not automatic compaction, when dashboard.json exceeds 5 MiB.
	SnapshotThresholdBytes int64 = 5 << 20
	// HistoryThresholdBytes triggers a reviewed history-rotation proposal, not
	// automatic rotation, when reachable data history exceeds 250 MiB.
	HistoryThresholdBytes int64 = 250 << 20
)

// SnapshotOverThreshold reports whether the snapshot archive threshold is exceeded.
func (m Measure) SnapshotOverThreshold() bool { return m.DashboardBytes > SnapshotThresholdBytes }

// HistoryOverThreshold reports whether reachable history exceeds its review threshold.
func (m Measure) HistoryOverThreshold() bool { return m.ReachableHistoryBytes > HistoryThresholdBytes }
