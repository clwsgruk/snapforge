package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/spf13/cobra"
)

var errWorkerFileTooLarge = errors.New("worker input exceeds the size limit")

type workerGitHub interface {
	collection.Gateway
	collection.InventoryReader
}

type workerDependencies struct {
	newGitHub func(github.Options) (workerGitHub, error)
	now       func() time.Time
	transport http.RoundTripper
}

func defaultWorkerDependencies() workerDependencies {
	return workerDependencies{
		newGitHub: func(options github.Options) (workerGitHub, error) {
			return github.NewWithToken(options)
		},
		now: time.Now,
	}
}

func (d workerDependencies) withTransport(transport http.RoundTripper) workerDependencies {
	d.transport = transport

	return d
}

func (d workerDependencies) client() (workerGitHub, error) {
	return d.clientWithToken(os.Getenv("GITHUB_TOKEN"))
}

func (d workerDependencies) clientWithToken(token string) (workerGitHub, error) {
	client, err := d.newGitHub(github.Options{AuthToken: token, Transport: d.transport})
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub client: %w", err)
	}

	return client, nil
}

func requireFlags(command *cobra.Command, names ...string) {
	for _, name := range names {
		if err := command.MarkFlagRequired(name); err != nil {
			panic(err) // The flag was declared immediately above; absence is a programmer error.
		}
	}
}

func readWorkerFile(path string, limit int64) ([]byte, error) {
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
		return nil, errWorkerFileTooLarge
	}

	return data, nil
}

func readOptionalWorkerFile(path string, limit int64) ([]byte, error) {
	if path == "" {
		return nil, nil
	}

	data, err := readWorkerFile(path, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	return data, err
}

func writeWorkerFile(path string, data []byte) error {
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

func removeWorkerFile(path string) error {
	if path == "" {
		return nil
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale worker output: %w", err)
	}

	return nil
}

func appendGitHubOutputs(path string, values map[string]string) error {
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
