package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	// Verify the opened descriptor, not a preceding path lookup. NONBLOCK and
	// NOFOLLOW prevent a substituted FIFO or symlink from stalling or escaping
	// the bounded regular-file read.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // A completed read determines the result.

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a bounded regular file", name)
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds the %d-byte limit", name, limit)
	}

	return data, nil
}

func providerResult(directory string) (Result, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Result{}, fmt.Errorf("open provider output: %w", err)
	}
	defer func() { _ = root.Close() }() // The bounded result is copied before return.

	data, err := readRegular(root, "result.json", 1<<20)
	if err != nil {
		return Result{}, fmt.Errorf("read agent result: %w", err)
	}

	var result Result

	unmarshalErr := json.Unmarshal(data, &result)
	if unmarshalErr != nil {
		return Result{}, fmt.Errorf("decode agent result: %w", unmarshalErr)
	}
	// Provider JSON cannot nominate paths in either the runner or monitor.
	result.PatchPath, result.LogPath = "", ""

	return result, nil
}

func createOutput(directory, name string) (*os.File, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }() // Open files retain their own descriptors.

	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
}

func realDirectory(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || resolved != absolute {
		return "", errors.New("directory must not contain symlink components")
	}

	info, err := os.Lstat(absolute)
	if err != nil || !info.IsDir() {
		return "", errors.New("path must identify an existing directory")
	}

	return absolute, nil
}
