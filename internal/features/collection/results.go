package collection

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

const (
	maxBatchArtifactFiles = 1024
	maxBatchArtifactBytes = 512 << 20
)

// LoadBatchResults reads valid batch JSON from an artifact directory tree.
// Malformed files are ignored and therefore become missing coverage at reconcile;
// unrelated matrix legs and well-formed retried results remain usable.
func LoadBatchResults(directory string) ([]BatchResult, error) {
	root := os.DirFS(directory)
	results := []BatchResult{}
	files, total := 0, 0

	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() || !entry.Type().IsRegular() || !strings.HasSuffix(path, ".json") {
			return nil
		}

		files++
		if files > maxBatchArtifactFiles {
			return fmt.Errorf("%w: too many batch artifacts", ErrInvalidBatch)
		}

		file, err := root.Open(path)
		if err != nil {
			return fmt.Errorf("open batch artifact: %w", err)
		}

		data, readErr := io.ReadAll(io.LimitReader(file, MaxBatchBytes+1))

		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return fmt.Errorf("read batch artifact: %w", err)
		}

		total += len(data)
		if total > maxBatchArtifactBytes {
			return fmt.Errorf("%w: batch artifacts exceed the aggregate size limit", ErrInvalidBatch)
		}

		result, err := DecodeBatchResult(data)
		if err == nil {
			results = append(results, result)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load batch results: %w", err)
	}

	return results, nil
}
