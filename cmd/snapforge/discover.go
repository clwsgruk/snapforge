package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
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
		workDir        string
	)

	command := &cobra.Command{
		Use:   "discover",
		Short: "Fetch Tokenator once and emit an immutable manifest and batch matrix",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			scanID := scanID

			if !command.Flags().Changed("scan-id") {
				id, err := workerprocess.RunID(0, false)
				if err != nil {
					return err
				}

				scanID = fmt.Sprintf("scan-%d", id)
			}

			runAttempt, err := workerprocess.RunAttempt(runAttempt, command.Flags().Changed("run-attempt"))
			if err != nil {
				return err
			}

			manifestOutput := scanWorkPath(command, workDir, "manifest-output", manifestOutput, "discovery/manifest.json")
			failureOutput := scanWorkPath(command, workDir, "failure-output", failureOutput, "discovery/discovery-failure.json")
			githubOutput := githubOutputPath(command, githubOutput)

			var usage scanUsage
			defer usage.report(command.ErrOrStderr())

			dependencies.now = nonNilNow(dependencies.now)
			failure := scan.NewDiscoveryFailure(scanID, repository, path, dependencies.now())

			var manifest scan.Manifest

			original, err := workerprocess.ReadOptionalFile(manifestInput, scan.MaxManifestBytes)
			if err != nil {
				return fmt.Errorf("read original manifest: %w", err)
			}

			if original != nil {
				manifest, err = scan.DecodeManifest(original)
				if err != nil {
					return err
				}

				if manifest.ScanID != scanID {
					return fmt.Errorf("%w: original manifest scan ID mismatch", scan.ErrInvalidManifest)
				}
			} else {
				client, err := dependencies.withTransport(&usage).client()
				if err != nil {
					return writeDiscoveryFailure(manifestOutput, failureOutput, githubOutput, runAttempt, failure)
				}

				manifest, err = scan.Discover(command.Context(), client, scan.DiscoverRequest{
					ScanID:              scanID,
					TokenatorRepository: repository,
					TokenatorPath:       path,
					BatchSize:           batchSize,
					FetchedAt:           dependencies.now(),
				})
				if err != nil {
					return writeDiscoveryFailure(manifestOutput, failureOutput, githubOutput, runAttempt, failure)
				}
			}

			data, err := manifest.Encode()
			if err != nil {
				return writeDiscoveryFailure(manifestOutput, failureOutput, githubOutput, runAttempt, failure)
			}

			if err := workerprocess.WriteFile(manifestOutput, data); err != nil {
				return err
			}

			if err := workerprocess.RemoveFile(failureOutput); err != nil {
				return err
			}

			matrix, err := discoveryMatrix(manifest)
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutput, map[string]string{
				"discovered":       "true",
				"inventory-digest": manifest.Inventory.Digest,
				"manifest-attempt": strconv.Itoa(runAttempt),
				"matrix":           matrix,
			})
		},
	}

	command.Flags().StringVar(&scanID, "scan-id", "", "Stable scan identity (defaults to scan-GITHUB_RUN_ID)")
	command.Flags().StringVar(&manifestInput, "manifest-input", "", "Original manifest to reuse on a workflow retry")
	command.Flags().StringVar(&manifestOutput, "manifest-output", "manifest.json", "Manifest artifact path")
	command.Flags().StringVar(&failureOutput, "failure-output", "discovery-failure.json", "Inventory failure artifact path")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	command.Flags().StringVar(&repository, "tokenator-repository", scan.DefaultTokenatorRepository, "Tokenator source repository")
	command.Flags().StringVar(&path, "tokenator-path", scan.DefaultTokenatorPath, "Tokenator file on the default branch")
	command.Flags().IntVar(&batchSize, "batch-size", scan.DefaultBatchSize, "Repositories per scan job")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Source manifest attempt (required when reusing a prior attempt)")
	command.Flags().StringVar(&workDir, "work-dir", "", "Job directory for default discovery artifact paths")

	return command
}

func writeDiscoveryFailure(manifestOutput, failureOutput, githubOutput string, runAttempt int, failure scan.DiscoveryFailure) error {
	if err := workerprocess.RemoveFile(manifestOutput); err != nil {
		return err
	}

	data, err := failure.Encode()
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(failureOutput, data); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(githubOutput, map[string]string{
		"discovered":       "false",
		"inventory-digest": "",
		"manifest-attempt": strconv.Itoa(runAttempt),
		"matrix":           `{"include":[]}`,
	})
}

func discoveryMatrix(manifest scan.Manifest) (string, error) {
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
