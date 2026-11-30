package collection

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	maxBatchArtifactFiles = 1024
	maxBatchArtifactBytes = 512 << 20
)

// LoadBatchArtifacts reads typed batch envelopes from an artifact directory
// tree. Detail JSON is attached only when its redacted schema, coverage and
// digest evidence all match. Malformed envelopes become missing coverage.
func LoadBatchArtifacts(directory string) ([]BatchArtifact, error) {
	root := os.DirFS(directory)
	artifacts := []BatchArtifact{}
	files, total := 0, 0

	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() || !entry.Type().IsRegular() || !strings.HasSuffix(path, "envelope.json") {
			return nil
		}

		files++
		if files > maxBatchArtifactFiles {
			return fmt.Errorf("%w: too many batch artifacts", ErrInvalidBatch)
		}

		data, err := readBatchArtifactFile(root, path, operation.MaxEnvelopeBytes)
		if err != nil {
			return err
		}

		total += len(data)
		if total > maxBatchArtifactBytes {
			return fmt.Errorf("%w: batch artifacts exceed the aggregate size limit", ErrInvalidBatch)
		}

		envelope, err := operation.Decode(data)
		if err != nil || envelope.Kind != operation.KindScan || envelope.Status != operation.StatusRunning ||
			envelope.Outcome != "" || envelope.ScanBatch == nil {
			return nil
		}

		artifact := BatchArtifact{Envelope: envelope}
		detailPath := strings.TrimSuffix(path, "envelope.json") + "batch-detail.json"

		detail, detailErr := readBatchArtifactFile(root, detailPath, MaxBatchBytes)
		if detailErr == nil {
			total += len(detail)

			if validateDetailArtifact(envelope, envelope.ScanBatch.ExpectedRepositories, detail) == nil {
				result, decodeErr := DecodeBatchResult(detail)
				if decodeErr == nil {
					artifact.Detail = &result
				}
			}
		}

		if total > maxBatchArtifactBytes {
			return fmt.Errorf("%w: batch artifacts exceed the aggregate size limit", ErrInvalidBatch)
		}

		artifacts = append(artifacts, artifact)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load batch artifacts: %w", err)
	}

	return artifacts, nil
}

func readBatchArtifactFile(root fs.FS, path string, limit int) ([]byte, error) {
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}

	data, readErr := io.ReadAll(io.LimitReader(file, int64(limit)+1))

	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, fmt.Errorf("read batch artifact: %w", err)
	}

	if len(data) > limit {
		return nil, fmt.Errorf("%w: batch artifact exceeds its size limit", ErrInvalidBatch)
	}

	return data, nil
}
