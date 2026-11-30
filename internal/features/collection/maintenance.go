package collection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	errInventoryFetchFailed          = errors.New("fetch Tokenator repository inventory")
	errInvalidInventory              = errors.New("tokenator repository inventory has configuration errors")
	errMissingPersistence            = errors.New("collection persistence is not configured")
	errInvalidSnapcraftersRepository = errors.New("invalid Snapcrafters repository")
)

// DiscoverRepositories reads and validates the Tokenator repository inventory.
// It performs no per-repository scans.
func (s *Service) DiscoverRepositories(ctx context.Context, options Options) ([]string, error) {
	errorsFound := []any{}
	collectedAt := s.now().UTC().Truncate(time.Second).Format(time.RFC3339)
	contents, ok := s.loadTokenator(ctx, options, collectedAt, &errorsFound)

	errErr := ctx.Err()
	if errErr != nil {
		return nil, errErr
	}

	if !ok {
		return nil, errInventoryFetchFailed
	}

	config, parseErrors := parseTokenatorConfig(contents)

	repositories := tokenatorRepositoryNames(config)
	if configErrors := makeConfigErrors(options, true, parseErrors, repositories); len(configErrors) > 0 {
		return nil, fmt.Errorf("%w: %d errors", errInvalidInventory, len(configErrors))
	}

	if s.store == nil {
		return nil, errMissingPersistence
	}

	_, saveDocumentErr := s.store.SaveDocument(ctx, "repository_inventory", "current", map[string]any{
		"collected_at": collectedAt, "repositories": repositories,
	})
	if saveDocumentErr != nil {
		return nil, fmt.Errorf("save repository inventory: %w", saveDocumentErr)
	}

	return repositories, nil
}

// CollectRepository gathers and persists one observation concerning exactly one repository.
func (s *Service) CollectRepository(ctx context.Context, options Options, repository string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(repository), "snapcrafters/")
	if name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w %q", errInvalidSnapcraftersRepository, repository)
	}

	if s.store == nil {
		return "", errMissingPersistence
	}

	fullName := "snapcrafters/" + name

	observation, capturedAt, err := s.observeRepository(ctx, options, name)
	if err != nil {
		return "", err
	}

	fingerprintData, err := json.Marshal(observation)
	if err != nil {
		return "", fmt.Errorf("encode repository observation fingerprint: %w", err)
	}

	hash := sha256.Sum256(fingerprintData)
	observation["material_fingerprint"] = hex.EncodeToString(hash[:])

	reference, err := s.store.CreateDocument(ctx, "repository_observation", fullName+":"+capturedAt.Format("20060102T150405.000000000Z"), observation)
	if err != nil {
		return "", fmt.Errorf("save repository observation: %w", err)
	}

	cacheDocumentErr := s.store.CacheDocument(ctx, "repository-observation", name, reference)
	if cacheDocumentErr != nil {
		return "", fmt.Errorf("publish latest repository observation: %w", cacheDocumentErr)
	}

	return reference, nil
}
