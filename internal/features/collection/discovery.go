package collection

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// DefaultTokenatorRepository is the canonical upstream inventory repository.
	DefaultTokenatorRepository = "snapcrafters/tokenator"
	// DefaultTokenatorPath is the inventory file on its default branch.
	DefaultTokenatorPath = "tokenator.yaml"
	// DiscoveryFailureSchemaVersion identifies a failed discovery result.
	DiscoveryFailureSchemaVersion = "snapforge-discovery-failure-v1"
	// MaxDiscoveryFailureBytes bounds a failed discovery artifact.
	MaxDiscoveryFailureBytes = 16 << 10
	discoveryErrorMessage    = "inventory-unavailable: Tokenator inventory could not be fetched or parsed"
)

// DiscoveryFailure records that no trustworthy manifest exists. It deliberately
// contains no upstream response or network error text, which could include credentials.
type DiscoveryFailure struct {
	SchemaVersion   string    `json:"schema_version"`
	ScanID          string    `json:"scan_id"`
	InventorySource string    `json:"inventory_source"`
	OccurredAt      time.Time `json:"occurred_at"`
	Error           string    `json:"error"`
}

// NewDiscoveryFailure returns a redacted inventory-unavailable result.
func NewDiscoveryFailure(scanID, repository, path string, occurredAt time.Time) DiscoveryFailure {
	if repository == "" {
		repository = DefaultTokenatorRepository
	}

	if path == "" {
		path = DefaultTokenatorPath
	}

	return DiscoveryFailure{
		SchemaVersion:   DiscoveryFailureSchemaVersion,
		ScanID:          scanID,
		InventorySource: inventorySourceURL(repository, path),
		OccurredAt:      occurredAt.UTC().Truncate(time.Second),
		Error:           discoveryErrorMessage,
	}
}

// Validate checks a failed discovery artifact before reconcile trusts its identity.
func (f DiscoveryFailure) Validate() error {
	switch {
	case f.SchemaVersion != DiscoveryFailureSchemaVersion,
		!scanIdentifier.MatchString(f.ScanID),
		f.InventorySource == "" || publishedURL(f.InventorySource) != f.InventorySource,
		f.OccurredAt.IsZero(),
		f.Error != discoveryErrorMessage:
		return fmt.Errorf("%w: malformed discovery failure", ErrInvalidInventory)
	default:
		return nil
	}
}

// Encode validates and encodes a discovery failure for reconcile.
func (f DiscoveryFailure) Encode() ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode discovery failure: %w", err)
	}

	return append(data, '\n'), nil
}

// DecodeDiscoveryFailure strictly decodes one failed discovery artifact.
func DecodeDiscoveryFailure(data []byte) (DiscoveryFailure, error) {
	if len(bytes.TrimSpace(data)) == 0 || len(data) > MaxDiscoveryFailureBytes {
		return DiscoveryFailure{}, fmt.Errorf("%w: empty or oversized discovery failure", ErrInvalidInventory)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var failure DiscoveryFailure
	if err := decoder.Decode(&failure); err != nil {
		return DiscoveryFailure{}, fmt.Errorf("%w: decode discovery failure: %w", ErrInvalidInventory, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return DiscoveryFailure{}, fmt.Errorf("%w: trailing discovery failure JSON", ErrInvalidInventory)
	}

	if err := failure.Validate(); err != nil {
		return DiscoveryFailure{}, err
	}

	return failure, nil
}

func inventorySourceURL(repository, path string) string {
	return "https://github.com/" + repository + "/blob/HEAD/" + path
}
