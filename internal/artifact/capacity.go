package artifact

import (
	"context"
	"fmt"
	"time"
)

// CapacityStatus describes logical bytes recorded in artifact metadata. It does
// not measure physical disk usage, temporary files, or unrecorded blobs.
type CapacityStatus struct {
	LogicalMetadataBytes    int64     `json:"logical_metadata_bytes"`
	ConfiguredCapacityBytes int64     `json:"configured_capacity_bytes"`
	CleanupThresholdBytes   int64     `json:"cleanup_threshold_bytes"`
	CollectionTargetBytes   int64     `json:"collection_target_bytes"`
	AboveCleanupThreshold   bool      `json:"above_cleanup_threshold"`
	SampledAt               time.Time `json:"sampled_at"`
}

// CapacityStatus samples logical metadata usage with one metadata read. It does
// not acquire the artifact lifecycle lock or inspect or modify artifact files.
// SampledAt records query completion; concurrent publication or collection may
// change usage afterward. AboveCleanupThreshold does not promise that collection
// can reclaim enough eligible artifacts to reach CollectionTargetBytes.
func (s *Store) CapacityStatus(ctx context.Context) (CapacityStatus, error) {
	usage, err := s.metadata.ArtifactUsage(ctx)
	if err != nil {
		return CapacityStatus{}, fmt.Errorf("read artifact logical metadata usage: %w", err)
	}

	cleanupThreshold := int64(float64(s.capacity) * DefaultCleanupRatio)

	return CapacityStatus{
		LogicalMetadataBytes:    usage,
		ConfiguredCapacityBytes: s.capacity,
		CleanupThresholdBytes:   cleanupThreshold,
		CollectionTargetBytes:   int64(float64(s.capacity) * DefaultWarningRatio),
		AboveCleanupThreshold:   usage > cleanupThreshold,
		SampledAt:               time.Now().UTC(),
	}, nil
}
