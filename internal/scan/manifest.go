package scan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// ManifestSchemaVersion identifies the immutable inventory passed to scan batches.
	ManifestSchemaVersion = "snapforge-scan-manifest-v1"
	// DefaultBatchSize amortizes worker startup over several repositories.
	DefaultBatchSize = 8
	// MaxBatchRepositories bounds one per-batch envelope and its evidence.
	MaxBatchRepositories = 10
	// MaxBatches matches the typed scan envelope's coverage limit and stays
	// below GitHub Actions' matrix job limit.
	MaxBatches = 128
	// MaxRepositories matches the typed scan envelope's inventory limit.
	MaxRepositories = 512
	// MaxManifestBytes bounds a decoded manifest artifact.
	MaxManifestBytes = 4 << 20
	// MaxInventoryBytes bounds the upstream Tokenator configuration.
	MaxInventoryBytes = 4 << 20
)

var (
	// ErrInvalidInventory reports an inventory that cannot provide complete coverage.
	ErrInvalidInventory = errors.New("invalid Tokenator inventory")
	// ErrInvalidManifest reports a malformed or internally inconsistent manifest.
	ErrInvalidManifest = errors.New("invalid scan manifest")
	// ErrBatchNotFound reports a batch ID absent from the manifest.
	ErrBatchNotFound = errors.New("scan batch not found")

	scanIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	scanDigest     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	inventoryPath  = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)
)

// InventorySource identifies the unpinned upstream file used for one discovery.
// Every batch receives the resulting immutable manifest, so later upstream
// changes and retried jobs cannot change the repository set for that attempt.
type InventorySource struct {
	Repository string    `json:"repository"`
	Path       string    `json:"path"`
	URL        string    `json:"url"`
	FetchedAt  time.Time `json:"fetched_at"`
	Digest     string    `json:"digest"`
}

// Batch is a deterministic, non-empty partition of the manifest repositories.
type Batch struct {
	ID           string   `json:"id"`
	Repositories []string `json:"repositories"`
}

// Manifest is the complete discovery output shared by every scan batch.
type Manifest struct {
	SchemaVersion string          `json:"schema_version"`
	ScanID        string          `json:"scan_id"`
	Inventory     InventorySource `json:"inventory"`
	Batches       []Batch         `json:"batches"`
}

// InventoryReader fetches a file from a GitHub repository at a ref.
type InventoryReader interface {
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// DiscoverRequest configures one inventory fetch and deterministic fan-out.
type DiscoverRequest struct {
	ScanID              string
	TokenatorRepository string
	TokenatorPath       string
	BatchSize           int
	FetchedAt           time.Time
}

// Discover fetches Tokenator's default-branch file once and builds an immutable
// manifest. Any parse problem rejects the whole inventory rather than silently
// omitting repositories and allowing their old findings to resolve.
func Discover(ctx context.Context, reader InventoryReader, request DiscoverRequest) (Manifest, error) {
	repository, path, contents, err := fetchInventory(ctx, reader, request)
	if err != nil {
		return Manifest{}, err
	}

	return NewManifest(request, repository, path, contents)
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

	if len(contents) == 0 || len(contents) > MaxInventoryBytes {
		return "", "", nil, fmt.Errorf("%w: content exceeds the supported size", ErrInvalidInventory)
	}

	return repository, path, contents, nil
}

// NewManifest parses already-fetched inventory bytes and partitions them. It is
// separated from Discover so tests and replay tools need no network access.
func NewManifest(request DiscoverRequest, repository, path string, contents []byte) (Manifest, error) {
	batchSize := request.BatchSize
	if batchSize == 0 {
		batchSize = DefaultBatchSize
	}

	if !scanIdentifier.MatchString(request.ScanID) || batchSize < 1 || batchSize > MaxBatchRepositories || request.FetchedAt.IsZero() {
		return Manifest{}, fmt.Errorf("%w: invalid discovery request", ErrInvalidManifest)
	}

	repositories, err := inventoryRepositories(contents)
	if err != nil {
		return Manifest{}, err
	}

	if len(repositories) > MaxRepositories || (len(repositories)+batchSize-1)/batchSize > MaxBatches {
		return Manifest{}, fmt.Errorf("%w: inventory exceeds %d repositories or %d batches", ErrInvalidInventory, MaxRepositories, MaxBatches)
	}

	batches := make([]Batch, 0, (len(repositories)+batchSize-1)/batchSize)
	for first := 0; first < len(repositories); first += batchSize {
		last := min(first+batchSize, len(repositories))
		batches = append(batches, Batch{
			ID:           fmt.Sprintf("batch-%04d", len(batches)+1),
			Repositories: slices.Clone(repositories[first:last]),
		})
	}

	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		ScanID:        request.ScanID,
		Inventory:     inventorySource(repository, path, request.FetchedAt, contents),
		Batches:       batches,
	}

	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}

	return manifest, nil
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
	digest := sha256.Sum256(contents)

	return InventorySource{
		Repository: repository,
		Path:       path,
		URL:        inventorySourceURL(repository, path),
		FetchedAt:  fetchedAt.UTC().Truncate(time.Second),
		Digest:     "sha256:" + hex.EncodeToString(digest[:]),
	}
}

// Batch returns a defensive copy of the identified batch.
func (m Manifest) Batch(id string) (Batch, error) {
	for _, batch := range m.Batches {
		if batch.ID == id {
			batch.Repositories = slices.Clone(batch.Repositories)

			return batch, nil
		}
	}

	return Batch{}, fmt.Errorf("%w: %s", ErrBatchNotFound, id)
}

// Repositories returns every expected repository in stable batch order.
func (m Manifest) Repositories() []string {
	var repositories []string

	for _, batch := range m.Batches {
		repositories = append(repositories, batch.Repositories...)
	}

	return repositories
}

// Encode validates and canonically encodes a manifest for its run-scoped artifact.
func (m Manifest) Encode() ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode scan manifest: %w", err)
	}

	return append(data, '\n'), nil
}

// DecodeManifest strictly decodes and validates one manifest artifact.
func DecodeManifest(data []byte) (Manifest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Manifest{}, fmt.Errorf("%w: empty artifact", ErrInvalidManifest)
	}

	if len(data) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("%w: artifact exceeds the size limit", ErrInvalidManifest)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("%w: decode: %w", ErrInvalidManifest, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("%w: artifact must contain one JSON value", ErrInvalidManifest)
	}

	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}

	return manifest, nil
}

// Validate checks all manifest identity, source and partitioning invariants.
func (m Manifest) Validate() error {
	var problems []string

	check := func(ok bool, message string) {
		if !ok {
			problems = append(problems, message)
		}
	}

	check(m.SchemaVersion == ManifestSchemaVersion, "unrecognised schema_version")
	check(scanIdentifier.MatchString(m.ScanID), "invalid scan_id")
	check(contentsRepositoryName(m.Inventory.Repository), "invalid inventory repository")
	check(inventoryPath.MatchString(m.Inventory.Path), "invalid inventory path")
	check(m.Inventory.URL == inventorySourceURL(m.Inventory.Repository, m.Inventory.Path), "inventory URL is not the default-branch source")
	check(!m.Inventory.FetchedAt.IsZero(), "inventory fetch time is required")
	check(scanDigest.MatchString(m.Inventory.Digest), "invalid inventory digest")
	check(len(m.Batches) > 0 && len(m.Batches) <= MaxBatches, "invalid batch count")

	seen := make(map[string]bool)
	ordered := make([]string, 0)

	for index, batch := range m.Batches {
		check(batch.ID == fmt.Sprintf("batch-%04d", index+1), "batch IDs are not contiguous")
		check(len(batch.Repositories) > 0 && len(batch.Repositories) <= MaxBatchRepositories, "batch repository count is invalid")

		for _, repository := range batch.Repositories {
			check(contentsRepositoryName(repository) && strings.HasPrefix(repository, "snapcrafters/"), "invalid batch repository")
			check(!seen[repository], "repository occurs in more than one batch")
			seen[repository] = true
			ordered = append(ordered, repository)
		}
	}

	check(slices.IsSorted(ordered), "repositories are not in deterministic order")
	check(len(ordered) > 0 && len(ordered) <= MaxRepositories, "invalid repository count")

	if len(problems) != 0 {
		return fmt.Errorf("%w: %s", ErrInvalidManifest, strings.Join(problems, "; "))
	}

	return nil
}

func contentsRepositoryName(repository string) bool {
	parts := strings.Split(repository, "/")

	return len(parts) == 2 && repositoryNamePattern.MatchString(parts[0]) && repositoryNamePattern.MatchString(parts[1])
}
