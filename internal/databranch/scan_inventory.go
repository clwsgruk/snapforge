package databranch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// MaxScanInventoryBytes bounds the same inventory file in Actions and in Git.
const MaxScanInventoryBytes = 128 << 10

// ScanInventoryPin binds every attempt of a run to its original source and repositories.
type ScanInventoryPin struct {
	RunID        int64                   `json:"run_id"`
	Inventory    operation.ScanInventory `json:"inventory"`
	Repositories []string                `json:"repositories"`
}

// Validate checks the pin's run, source, digest and complete repository list.
func (p ScanInventoryPin) Validate(runID int64) error {
	at := p.Inventory.FetchedAt
	if runID <= 0 || p.RunID != runID || !operation.ValidScanInventorySource(p.Inventory.Source) ||
		!operation.ValidPayloadDigest(p.Inventory.Digest) || at.IsZero() || at.Location() != time.UTC || at.Nanosecond() != 0 ||
		len(p.Repositories) == 0 || len(p.Repositories) > operation.MaxScanRepositories {
		return fmt.Errorf("%w: invalid pinned scan inventory for run %d", ErrInvalidRecord, runID)
	}

	seen := make(map[string]bool, len(p.Repositories))
	for _, repo := range p.Repositories {
		lower := strings.ToLower(repo)
		if !operation.ValidScanRepository(repo) || seen[lower] {
			return fmt.Errorf("%w: invalid or duplicate repository in scan inventory", ErrInvalidRecord)
		}

		seen[lower] = true
	}

	return nil
}

// Encode writes a valid discovery artifact or publisher record within its read limit.
func (p ScanInventoryPin) Encode() ([]byte, error) {
	if err := p.Validate(p.RunID); err != nil {
		return nil, err
	}

	data, err := EncodeRecord(p)
	if err != nil {
		return nil, err
	}

	if len(data) > MaxScanInventoryBytes {
		return nil, fmt.Errorf("%w: oversized scan inventory", ErrInvalidRecord)
	}

	return data, nil
}

// DecodeScanInventory checks one bounded inventory file against its run.
func DecodeScanInventory(data []byte, runID int64) (ScanInventoryPin, error) {
	var pin ScanInventoryPin
	if len(data) > MaxScanInventoryBytes {
		return pin, fmt.Errorf("%w: oversized scan inventory", ErrInvalidRecord)
	}

	if err := DecodeRecord(data, &pin); err != nil {
		return ScanInventoryPin{}, err
	}

	if err := pin.Validate(runID); err != nil {
		return ScanInventoryPin{}, err
	}

	return pin, nil
}

// ScanInventoryAt reads the original run inventory from a pinned data revision.
func (r Reader) ScanInventoryAt(ctx context.Context, client ContentsReader, sha string, runID int64) (ScanInventoryPin, error) {
	if runID <= 0 {
		return ScanInventoryPin{}, fmt.Errorf("%w: invalid scan inventory run ID", ErrInvalidRecord)
	}

	data, err := r.recordAt(ctx, client, sha, ScanInventoryPath(runID))
	if err != nil {
		return ScanInventoryPin{}, err
	}

	return DecodeScanInventory(data, runID)
}
