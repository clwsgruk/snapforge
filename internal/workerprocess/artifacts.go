// Package workerprocess adapts the GitHub Actions environment and worker artifact filesystem.
package workerprocess

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var errFileTooLarge = errors.New("worker input exceeds the size limit")

// ReadFile reads a worker input with an explicit byte limit.
func ReadFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	data, readErr := io.ReadAll(io.LimitReader(file, limit+1))

	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, errFileTooLarge
	}

	return data, nil
}

// ReadOptionalFile reads an optional worker input with an explicit byte limit.
func ReadOptionalFile(path string, limit int64) ([]byte, error) {
	if path == "" {
		return nil, nil
	}

	data, err := ReadFile(path, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	return data, err
}

// WriteFile atomically replaces a worker artifact, creating parent directories as needed.
func WriteFile(path string, data []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create worker output directory: %w", err)
	}

	file, err := os.CreateTemp(directory, ".snapforge-output-*")
	if err != nil {
		return fmt.Errorf("create worker output: %w", err)
	}

	temporary := file.Name()
	defer func() { _ = os.Remove(temporary) }() // Rename removes the temporary name; cleanup is best effort otherwise.

	_, writeErr := file.Write(data)

	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write worker output: %w", err)
	}

	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("publish worker output: %w", err)
	}

	return nil
}

// RemoveFile removes a stale worker artifact, with an empty or missing path treated as success.
func RemoveFile(path string) error {
	if path == "" {
		return nil
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale worker output: %w", err)
	}

	return nil
}

// AppendGitHubOutputs appends sorted, escaped values to the Actions output file.
func AppendGitHubOutputs(path string, values map[string]string) error {
	if path == "" {
		return nil
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	var output strings.Builder

	for _, key := range keys {
		value := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(values[key])
		output.WriteString(key + "=" + value + "\n")
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open GitHub outputs: %w", err)
	}

	_, writeErr := io.WriteString(file, output.String())
	closeErr := file.Close()

	return errors.Join(writeErr, closeErr)
}
