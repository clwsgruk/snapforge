package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var (
	errSymlinkLogDirectory = errors.New("command log directory must not contain symlinks")
	errNonRegularLog       = errors.New("command log must be a regular file")
)

func openCommandLog(path string) (*os.File, error) {
	directory := filepath.Dir(path)

	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil || resolved != directory {
		return nil, errSymlinkLogDirectory
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open command log directory: %w", err)
	}

	defer func() { _ = root.Close() }() // The opened log owns its file descriptor.
	// Open without truncation, reject symlinks/FIFOs, then truncate the verified
	// regular file. NONBLOCK prevents a substituted FIFO from stalling the host.
	file, err := root.OpenFile(filepath.Base(path), os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open command log: %w", err)
	}

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(errNonRegularLog, err, file.Close())
	}

	truncateErr := file.Truncate(0)
	if truncateErr != nil {
		return nil, errors.Join(truncateErr, file.Close())
	}

	return file, nil
}
