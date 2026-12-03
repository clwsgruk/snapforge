package scan

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/databranch"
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
	// maxInventoryBytes bounds the upstream Tokenator configuration.
	maxInventoryBytes = 4 << 20
)

// ErrInvalidInventory reports an inventory that cannot provide complete coverage.
var ErrInvalidInventory = errors.New("invalid Tokenator inventory")

// ErrInventoryNotPublished means the verified data revision has no pin for this run.
var ErrInventoryNotPublished = fmt.Errorf("%w: no signed inventory for this run", ErrInvalidInventory)

var inventoryPath = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)

// PinInventory discovers and writes the original inventory on the first attempt.
func PinInventory(ctx context.Context, request DiscoverRequest, output string, open func() (InventoryReader, error), now func() time.Time) error {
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

	pin := databranch.ScanInventoryPin{
		RunID: request.RunID, Inventory: inventorySource(repository, path, now(), contents), Repositories: names,
	}

	return writePin(output, pin)
}

// RestoreInventory reads the original inventory at a verified data revision.
// Only an absent pin at that revision permits the first attempt's Actions upload.
func RestoreInventory(ctx context.Context, run operation.Run, input, output string, client databranch.Client) error {
	reader := databranch.Reader{Repository: run.Repository}

	sha, err := reader.ResolveTrusted(ctx, client)
	if err != nil {
		return fmt.Errorf("%w: verify original inventory revision: %w", ErrInvalidInventory, err)
	}

	pin, err := reader.ScanInventoryAt(ctx, client, sha, run.ID)
	if err == nil {
		return writePin(output, pin)
	}

	if failure, ok := errors.AsType[*api.HTTPError](err); !ok || failure.StatusCode != http.StatusNotFound {
		return fmt.Errorf("%w: read original signed inventory: %w", ErrInvalidInventory, err)
	}

	if input == "" {
		return ErrInventoryNotPublished
	}

	data, err := workerprocess.ReadFile(input, databranch.MaxScanInventoryBytes)
	if err != nil {
		return fmt.Errorf("%w: could not read the original immutable inventory. Start a fresh scan", ErrInvalidInventory)
	}

	pin, err = databranch.DecodeScanInventory(data, run.ID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInventory, err)
	}

	return writePin(output, pin)
}

func writePin(output string, pin databranch.ScanInventoryPin) error {
	data, err := pin.Encode()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInventory, err)
	}

	return workerprocess.WriteFile(output, data)
}

// InventoryReader fetches a file from a GitHub repository at a ref.
type InventoryReader interface {
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// DiscoverRequest configures one pinned Tokenator inventory fetch.
type DiscoverRequest struct {
	RunID               int64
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

func inventorySource(repository, path string, fetchedAt time.Time, contents []byte) operation.ScanInventory {
	return operation.ScanInventory{
		Source: inventorySourceURL(repository, path), FetchedAt: fetchedAt.UTC().Truncate(time.Second),
		Digest: operation.PayloadDigest(contents),
	}
}

func contentsRepositoryName(repository string) bool {
	parts := strings.Split(repository, "/")

	return len(parts) == 2 && repositoryNamePattern.MatchString(parts[0]) && repositoryNamePattern.MatchString(parts[1])
}

func inventorySourceURL(repository, path string) string {
	return "https://github.com/" + repository + "/blob/HEAD/" + path
}
