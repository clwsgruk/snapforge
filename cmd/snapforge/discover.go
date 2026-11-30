package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/spf13/cobra"
)

func newDiscoverCommand(dependencies workerDependencies) *cobra.Command {
	var (
		scanID         string
		manifestInput  string
		manifestOutput string
		failureOutput  string
		githubOutput   string
		repository     string
		path           string
		batchSize      int
		runAttempt     int
	)

	command := &cobra.Command{
		Use:   "discover",
		Short: "Fetch Tokenator once and emit an immutable manifest and batch matrix",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			var usage scanUsage
			defer usage.report(command.ErrOrStderr())

			dependencies.now = nonNilNow(dependencies.now)
			failure := collection.NewDiscoveryFailure(scanID, repository, path, dependencies.now())

			var manifest collection.Manifest

			original, err := readOptionalWorkerFile(manifestInput, collection.MaxManifestBytes)
			if err != nil {
				return fmt.Errorf("read original manifest: %w", err)
			}

			if original != nil {
				manifest, err = collection.DecodeManifest(original)
				if err != nil {
					return err
				}

				if manifest.ScanID != scanID {
					return fmt.Errorf("%w: original manifest scan ID mismatch", collection.ErrInvalidManifest)
				}
			} else {
				client, err := dependencies.withTransport(&usage).client()
				if err != nil {
					return writeDiscoveryFailure(command, manifestOutput, failureOutput, githubOutput, runAttempt, failure)
				}

				manifest, err = collection.Discover(command.Context(), client, collection.DiscoverRequest{
					ScanID:              scanID,
					TokenatorRepository: repository,
					TokenatorPath:       path,
					BatchSize:           batchSize,
					FetchedAt:           dependencies.now(),
				})
				if err != nil {
					return writeDiscoveryFailure(command, manifestOutput, failureOutput, githubOutput, runAttempt, failure)
				}
			}

			data, err := manifest.Encode()
			if err != nil {
				return writeDiscoveryFailure(command, manifestOutput, failureOutput, githubOutput, runAttempt, failure)
			}

			if err := writeWorkerFile(manifestOutput, data); err != nil {
				return err
			}

			if err := removeWorkerFile(failureOutput); err != nil {
				return err
			}

			matrix, err := discoveryMatrix(manifest)
			if err != nil {
				return err
			}

			return appendGitHubOutputs(githubOutput, map[string]string{
				"discovered":       "true",
				"inventory-digest": manifest.Inventory.Digest,
				"manifest-attempt": strconv.Itoa(runAttempt),
				"matrix":           matrix,
			})
		},
	}

	command.Flags().StringVar(&scanID, "scan-id", "", "Stable scan and operation identity")
	command.Flags().StringVar(&manifestInput, "manifest-input", "", "Original manifest to reuse on a workflow retry")
	command.Flags().StringVar(&manifestOutput, "manifest-output", "manifest.json", "Manifest artifact path")
	command.Flags().StringVar(&failureOutput, "failure-output", "discovery-failure.json", "Inventory failure artifact path")
	command.Flags().StringVar(&githubOutput, "github-output", "", "GitHub step output file")
	command.Flags().StringVar(&repository, "tokenator-repository", collection.DefaultTokenatorRepository, "Tokenator source repository")
	command.Flags().StringVar(&path, "tokenator-path", collection.DefaultTokenatorPath, "Tokenator file on the default branch")
	command.Flags().IntVar(&batchSize, "batch-size", collection.DefaultBatchSize, "Repositories per scan job")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Discovery workflow run attempt")
	requireFlags(command, "scan-id")

	return command
}

func writeDiscoveryFailure(_ *cobra.Command, manifestOutput, failureOutput, githubOutput string, runAttempt int, failure collection.DiscoveryFailure) error {
	if err := removeWorkerFile(manifestOutput); err != nil {
		return err
	}

	data, err := failure.Encode()
	if err != nil {
		return err
	}

	if err := writeWorkerFile(failureOutput, data); err != nil {
		return err
	}

	return appendGitHubOutputs(githubOutput, map[string]string{
		"discovered":       "false",
		"inventory-digest": "",
		"manifest-attempt": strconv.Itoa(runAttempt),
		"matrix":           `{"include":[]}`,
	})
}

func discoveryMatrix(manifest collection.Manifest) (string, error) {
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

func nonNilNow(now func() time.Time) func() time.Time {
	if now == nil {
		return time.Now
	}

	return now
}
