package scan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const artifactPageSize = 100

var errPriorDiscovery = errors.New("cannot verify prior discovery artifacts")

// PriorDiscovery identifies a native Actions download for the current monitor run.
type PriorDiscovery struct {
	Run             operation.Run
	Directory       string
	DownloadOutcome operation.StepOutcome
}

// ArtifactLookup reads run-scoped artifact metadata from GitHub.
type ArtifactLookup interface {
	Get(context.Context, string, any) error
}

type discoveryArtifact struct {
	name    string
	attempt int
}

// Select returns the latest earlier manifest path and its producing attempt.
// A successful empty or failure-only download permits fresh discovery only if
// GitHub shows no missing discovery artifacts or earlier batches.
func (p PriorDiscovery) Select(ctx context.Context, open func() (ArtifactLookup, error)) (string, int, error) {
	if p.Run.Attempt == 1 {
		return "", p.Run.Attempt, nil
	}

	if p.DownloadOutcome != operation.StepSuccess {
		return "", 0, fmt.Errorf("%w: prior artifact download did not succeed", errPriorDiscovery)
	}

	artifacts, err := p.downloaded()
	if err != nil {
		return "", 0, err
	}

	for _, artifact := range artifacts {
		path, err := p.manifest(artifact.name)
		if err != nil {
			return "", 0, err
		}

		if path != "" {
			return path, artifact.attempt, nil
		}
	}

	api, err := open()
	if err != nil {
		return "", 0, err
	}

	if err := p.verifyNoManifest(ctx, api, artifacts); err != nil {
		return "", 0, err
	}

	return "", p.Run.Attempt, nil
}

func (p PriorDiscovery) downloaded() ([]discoveryArtifact, error) {
	entries, err := os.ReadDir(p.Directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // The download action creates no directories for zero matches.
	}

	if err != nil {
		return nil, fmt.Errorf("%w: list downloaded discovery artifacts: %w", errPriorDiscovery, err)
	}

	var artifacts []discoveryArtifact

	for _, entry := range entries {
		attempt, content := p.priorArtifact(entry.Name())
		if content != "discovery" {
			continue
		}

		if !entry.IsDir() {
			return nil, fmt.Errorf("%w: attempt %d discovery artifact is not a directory", errPriorDiscovery, attempt)
		}

		artifacts = append(artifacts, discoveryArtifact{name: entry.Name(), attempt: attempt})
	}

	slices.SortFunc(artifacts, func(a, b discoveryArtifact) int { return b.attempt - a.attempt })

	return artifacts, nil
}

func (p PriorDiscovery) priorArtifact(name string) (int, string) {
	prefix := fmt.Sprintf("monitor-%d-attempt-", p.Run.ID)
	suffix, found := strings.CutPrefix(name, prefix)
	rawAttempt, content, separated := strings.Cut(suffix, "-")
	attempt, err := strconv.Atoi(rawAttempt)

	if !found || !separated || err != nil || attempt < 1 || attempt >= p.Run.Attempt || rawAttempt != strconv.Itoa(attempt) {
		return 0, ""
	}

	return attempt, content
}

func (p PriorDiscovery) manifest(name string) (string, error) {
	directory := filepath.Join(p.Directory, name)
	manifest := filepath.Join(directory, "manifest.json")
	failure := filepath.Join(directory, "discovery-failure.json")

	hasManifest, err := priorFileExists(manifest)
	if err != nil {
		return "", err
	}

	hasFailure, err := priorFileExists(failure)
	if err != nil {
		return "", err
	}

	switch {
	case hasManifest && !hasFailure:
		return manifest, nil
	case !hasManifest && hasFailure:
		return "", p.validateFailure(failure)
	default:
		return "", fmt.Errorf("%w: expected a manifest or a discovery failure", errPriorDiscovery)
	}
}

func priorFileExists(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("%w: inspect downloaded discovery file: %w", errPriorDiscovery, err)
	}

	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%w: downloaded discovery file is not regular", errPriorDiscovery)
	}

	return true, nil
}

func (p PriorDiscovery) validateFailure(path string) error {
	data, err := workerprocess.ReadFile(path, MaxDiscoveryFailureBytes)
	if err != nil {
		return fmt.Errorf("%w: read prior discovery failure: %w", errPriorDiscovery, err)
	}

	failure, err := DecodeDiscoveryFailure(data)
	if err != nil {
		return fmt.Errorf("%w: read prior discovery failure: %w", errPriorDiscovery, err)
	}

	if failure.ScanID != fmt.Sprintf("scan-%d", p.Run.ID) {
		return fmt.Errorf("%w: prior discovery failure has a different scan ID", errPriorDiscovery)
	}

	return nil
}

type runArtifact struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type artifactPage struct {
	Total     *int          `json:"total_count"`
	Artifacts []runArtifact `json:"artifacts"`
}

func (p PriorDiscovery) verifyNoManifest(ctx context.Context, api ArtifactLookup, downloaded []discoveryArtifact) error {
	seenNames := make(map[string]bool, len(downloaded))
	for _, artifact := range downloaded {
		seenNames[artifact.name] = true
	}

	seenIDs := make(map[int64]bool)

	var total int

	for page := 1; ; page++ {
		path := fmt.Sprintf("repos/%s/actions/runs/%d/artifacts?per_page=%d&page=%d", p.Run.Repository, p.Run.ID, artifactPageSize, page)

		var response artifactPage

		if err := api.Get(ctx, path, &response); err != nil {
			return fmt.Errorf("%w: list run artifacts: %w", errPriorDiscovery, err)
		}

		if err := p.verifyPage(response, seenNames, seenIDs); err != nil {
			return err
		}

		if page == 1 {
			total = *response.Total
		}

		if *response.Total != total {
			return fmt.Errorf("%w: run artifact count changed during lookup", errPriorDiscovery)
		}

		if len(seenIDs) == total {
			return nil
		}

		if len(seenIDs) > total || len(response.Artifacts) < artifactPageSize {
			return fmt.Errorf("%w: incomplete run artifact metadata", errPriorDiscovery)
		}
	}
}

func (p PriorDiscovery) verifyPage(page artifactPage, seenNames map[string]bool, seenIDs map[int64]bool) error {
	if page.Total == nil || page.Artifacts == nil {
		return fmt.Errorf("%w: missing run artifact metadata", errPriorDiscovery)
	}

	for _, artifact := range page.Artifacts {
		if artifact.ID <= 0 || artifact.Name == "" || seenIDs[artifact.ID] {
			return fmt.Errorf("%w: inconsistent run artifact metadata", errPriorDiscovery)
		}

		seenIDs[artifact.ID] = true

		attempt, content := p.priorArtifact(artifact.Name)
		if (content == "discovery" && !seenNames[artifact.Name]) || strings.HasPrefix(content, "batch-") {
			return fmt.Errorf("%w: attempt %d has an unavailable manifest", errPriorDiscovery, attempt)
		}
	}

	return nil
}
