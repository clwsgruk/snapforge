package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const pinSchema = "snapforge-scan-inventory-v1"

// PinnedInventory contains the immutable, flat repository list for one scan.
type PinnedInventory struct {
	SchemaVersion string          `json:"schema_version"`
	ScanID        string          `json:"scan_id"`
	Inventory     InventorySource `json:"inventory"`
	Repositories  []string        `json:"repositories"`
}

// PinInventory fetches and writes a discovery artifact for an initial attempt,
// or verifies and copies the workflow's immutable download on a rerun.
func PinInventory(ctx context.Context, request DiscoverRequest, attempt int, input, output string, open func() (InventoryReader, error), now func() time.Time) error {
	if attempt > 1 {
		return reusePinnedInventory(request.ScanID, input, output)
	}

	if attempt != 1 || input != "" {
		return fmt.Errorf("%w: unexpected inventory source for initial attempt", ErrInvalidInventory)
	}

	client, err := open()
	if err != nil {
		return fmt.Errorf("%w: could not open Tokenator inventory client", ErrInvalidInventory)
	}

	repository, path, contents, err := fetchInventory(ctx, client, request)
	if err != nil {
		return fmt.Errorf("%w: could not fetch Tokenator inventory", ErrInvalidInventory)
	}

	names, err := inventoryRepositories(contents)
	if err != nil {
		return err
	}

	pin := PinnedInventory{
		SchemaVersion: pinSchema, ScanID: request.ScanID,
		Inventory: inventorySource(repository, path, now(), contents), Repositories: names,
	}
	if err := pin.validate(request.ScanID); err != nil {
		return err
	}

	data, err := json.Marshal(pin)
	if err != nil {
		return fmt.Errorf("encode pinned inventory: %w", err)
	}

	return workerprocess.WriteFile(output, data)
}

func reusePinnedInventory(scanID, input, output string) error {
	data, err := workerprocess.ReadFile(input, MaxManifestBytes)
	if err != nil {
		return fmt.Errorf("%w: could not read the original immutable inventory. Start a fresh scan", ErrInvalidInventory)
	}

	if _, err := decodePinnedInventory(data, scanID); err != nil {
		return err
	}

	return workerprocess.WriteFile(output, data)
}

func decodePinnedInventory(data []byte, scanID string) (PinnedInventory, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var pin PinnedInventory
	if err := decoder.Decode(&pin); err != nil {
		return PinnedInventory{}, fmt.Errorf("%w: malformed pinned inventory", ErrInvalidInventory)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return PinnedInventory{}, fmt.Errorf("%w: pinned inventory must contain one JSON value", ErrInvalidInventory)
	}

	return pin, pin.validate(scanID)
}

func (p PinnedInventory) validate(scanID string) error {
	if p.SchemaVersion != pinSchema || p.ScanID != scanID || !scanIdentifier.MatchString(p.ScanID) ||
		!contentsRepositoryName(p.Inventory.Repository) || !inventoryPath.MatchString(p.Inventory.Path) ||
		p.Inventory.URL != inventorySourceURL(p.Inventory.Repository, p.Inventory.Path) ||
		!utcWholeSeconds(p.Inventory.FetchedAt) || !scanDigest.MatchString(p.Inventory.Digest) ||
		len(p.Repositories) == 0 || len(p.Repositories) > operation.MaxScanRepositories || !slices.IsSorted(p.Repositories) {
		return fmt.Errorf("%w: pinned inventory identity, source or repository list", ErrInvalidInventory)
	}

	seen := make(map[string]bool, len(p.Repositories))
	for _, name := range p.Repositories {
		lower := strings.ToLower(name)
		if !operation.ValidScanRepository(name) || seen[lower] {
			return fmt.Errorf("%w: invalid or duplicate pinned repository", ErrInvalidInventory)
		}

		seen[lower] = true
	}

	return nil
}
