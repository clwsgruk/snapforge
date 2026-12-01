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
// tree. Malformed envelopes become missing coverage. Batch workers validate
// and bind their detail artifacts before publishing; fan-in only reads envelopes.
func LoadBatchArtifacts(directory string) ([]operation.Envelope, error) {
	root := os.DirFS(directory)
	artifacts := []operation.Envelope{}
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

		artifacts = append(artifacts, envelope)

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
