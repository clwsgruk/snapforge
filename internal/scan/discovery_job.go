package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// DiscoveryJob runs discovery and records the resulting artifacts and Actions outputs.
type DiscoveryJob struct {
	Request        DiscoverRequest
	ManifestInput  string
	ManifestOutput string
	FailureOutput  string
	GitHubOutput   string
	RunAttempt     int
}

// Run reuses the required original when a manifest path was supplied.
// It only opens the inventory client for fresh discovery.
func (j DiscoveryJob) Run(ctx context.Context, open func() (InventoryReader, error), now func() time.Time) error {
	if j.ManifestInput != "" {
		return j.reuseManifest()
	}

	failure := NewDiscoveryFailure(j.Request.ScanID, j.Request.TokenatorRepository, j.Request.TokenatorPath, now())

	manifest, err := fetchManifest(ctx, open, j.Request, now)
	if err != nil {
		return j.writeFailure(failure)
	}

	data, err := manifest.Encode()
	if err != nil {
		return j.writeFailure(failure)
	}

	return j.writeSuccess(manifest, data)
}

func (j DiscoveryJob) reuseManifest() error {
	original, err := workerprocess.ReadFile(j.ManifestInput, MaxManifestBytes)
	if err != nil {
		return fmt.Errorf("read original manifest: %w", err)
	}

	manifest, err := DecodeManifest(original)
	if err != nil {
		return err
	}

	if manifest.ScanID != j.Request.ScanID {
		return fmt.Errorf("%w: original manifest scan ID mismatch", ErrInvalidManifest)
	}

	data, err := manifest.Encode()
	if err != nil {
		return err
	}

	return j.writeSuccess(manifest, data)
}

func fetchManifest(ctx context.Context, open func() (InventoryReader, error), request DiscoverRequest, now func() time.Time) (Manifest, error) {
	client, err := open()
	if err != nil {
		return Manifest{}, err
	}

	request.FetchedAt = now()

	return Discover(ctx, client, request)
}

func (j DiscoveryJob) writeSuccess(manifest Manifest, data []byte) error {
	if err := workerprocess.WriteFile(j.ManifestOutput, data); err != nil {
		return err
	}

	if err := workerprocess.RemoveFile(j.FailureOutput); err != nil {
		return err
	}

	matrix, err := discoveryMatrix(manifest)
	if err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"discovered":       "true",
		"inventory-digest": manifest.Inventory.Digest,
		"manifest-attempt": strconv.Itoa(j.RunAttempt),
		"matrix":           matrix,
	})
}

func (j DiscoveryJob) writeFailure(failure DiscoveryFailure) error {
	if err := workerprocess.RemoveFile(j.ManifestOutput); err != nil {
		return err
	}

	data, err := failure.Encode()
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(j.FailureOutput, data); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"discovered":       "false",
		"inventory-digest": "",
		"manifest-attempt": strconv.Itoa(j.RunAttempt),
		"matrix":           `{"include":[]}`,
	})
}

func discoveryMatrix(manifest Manifest) (string, error) {
	type matrixBatch struct {
		BatchID string `json:"batch_id"`
	}

	batches := make([]matrixBatch, len(manifest.Batches))
	for index, batch := range manifest.Batches {
		batches[index] = matrixBatch{BatchID: batch.ID}
	}

	data, err := json.Marshal(struct {
		Include []matrixBatch `json:"include"`
	}{Include: batches})
	if err != nil {
		return "", fmt.Errorf("encode discovery matrix: %w", err)
	}

	return string(data), nil
}
