package agentruntime

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

var errNotRegular = errors.New("expected a regular file")

func readRegularFile(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}

	return io.ReadAll(file)
}

// The host allocates a fresh output directory for each attempt. Exclusive
// creation avoids following links or truncating files supplied by OpenCode.
func createPrivate(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
}

func writeJSON(dir, name string, value any) error {
	if value == nil {
		return writePrivate(dir, name, nil)
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return writePrivate(dir, name, append(data, '\n'))
}

// Publish a complete file under its conventional name. Replacing a name
// also makes result retries safe if the child left a symlink or hard link.
func writePrivate(dir, name string, data []byte) error {
	file, err := os.CreateTemp(dir, ".snapforge-agent-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()

	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}

	return os.Rename(file.Name(), filepath.Join(dir, name))
}
