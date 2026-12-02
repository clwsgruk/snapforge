package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	// DefaultTokenatorRepository is the canonical upstream inventory repository.
	DefaultTokenatorRepository = "snapcrafters/tokenator"
	// DefaultTokenatorPath is the inventory file on its default branch.
	DefaultTokenatorPath = "tokenator.yaml"
	// DefaultInventorySource is the canonical inventory URL.
	DefaultInventorySource = "https://github.com/" + DefaultTokenatorRepository + "/blob/HEAD/" + DefaultTokenatorPath
	pinSchema              = "snapforge-scan-inventory-v1"
	// maxPinnedInventoryBytes bounds a decoded inventory artifact.
	maxPinnedInventoryBytes = 128 << 10
	// maxInventoryBytes bounds the upstream Tokenator configuration.
	maxInventoryBytes = 4 << 20
)

// ErrInvalidInventory reports an inventory that cannot provide complete coverage.
var ErrInvalidInventory = errors.New("invalid Tokenator inventory")

var inventoryPath = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)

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
	data, err := workerprocess.ReadFile(input, maxPinnedInventoryBytes)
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
	if p.SchemaVersion != pinSchema || p.ScanID != scanID || !operation.ValidIdentifier(p.ScanID) ||
		!contentsRepositoryName(p.Inventory.Repository) || !inventoryPath.MatchString(p.Inventory.Path) ||
		p.Inventory.URL != inventorySourceURL(p.Inventory.Repository, p.Inventory.Path) ||
		!utcWholeSeconds(p.Inventory.FetchedAt) || !operation.ValidPayloadDigest(p.Inventory.Digest) ||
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

// InventorySource identifies the immutable Tokenator inventory used for this scan.
type InventorySource struct {
	Repository string    `json:"repository"`
	Path       string    `json:"path"`
	URL        string    `json:"url"`
	FetchedAt  time.Time `json:"fetched_at"`
	Digest     string    `json:"digest"`
}

// InventoryReader fetches a file from a GitHub repository at a ref.
type InventoryReader interface {
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// DiscoverRequest configures one pinned Tokenator inventory fetch.
type DiscoverRequest struct {
	ScanID              string
	TokenatorRepository string
	TokenatorPath       string
}

func fetchInventory(ctx context.Context, reader InventoryReader, request DiscoverRequest) (string, string, []byte, error) {
	repository := request.TokenatorRepository
	if repository == "" {
		repository = DefaultTokenatorRepository
	}

	path := strings.TrimPrefix(request.TokenatorPath, "/")
	if path == "" {
		path = DefaultTokenatorPath
	}

	if !contentsRepositoryName(repository) || !inventoryPath.MatchString(path) {
		return "", "", nil, fmt.Errorf("%w: invalid source coordinates", ErrInvalidInventory)
	}

	contents, err := reader.RawContents(ctx, repository, path, "HEAD")
	if err != nil {
		return "", "", nil, fmt.Errorf("fetch Tokenator inventory: %w", err)
	}

	if len(contents) == 0 || len(contents) > maxInventoryBytes {
		return "", "", nil, fmt.Errorf("%w: content exceeds the supported size", ErrInvalidInventory)
	}

	return repository, path, contents, nil
}

func inventoryRepositories(contents []byte) ([]string, error) {
	config, problems := parseTokenatorConfig(string(contents))
	if len(problems) != 0 || config.Organisation != "snapcrafters" || len(config.Repositories) == 0 {
		return nil, fmt.Errorf("%w: %d configuration problems", ErrInvalidInventory, len(problems))
	}

	repositories := make([]string, 0, len(config.Repositories))
	for _, repository := range config.Repositories {
		repositories = append(repositories, config.Organisation+"/"+repository.Name)
	}

	return repositories, nil
}

func inventorySource(repository, path string, fetchedAt time.Time, contents []byte) InventorySource {
	return InventorySource{
		Repository: repository,
		Path:       path,
		URL:        inventorySourceURL(repository, path),
		FetchedAt:  fetchedAt.UTC().Truncate(time.Second),
		Digest:     operation.PayloadDigest(contents),
	}
}

func contentsRepositoryName(repository string) bool {
	parts := strings.Split(repository, "/")

	return len(parts) == 2 && repositoryNamePattern.MatchString(parts[0]) && repositoryNamePattern.MatchString(parts[1])
}

func inventorySourceURL(repository, path string) string {
	return "https://github.com/" + repository + "/blob/HEAD/" + path
}
