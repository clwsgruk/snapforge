package artifact

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockLifecycle serializes metadata and blob transitions across Store instances
// and processes sharing a root. The lock file is permanent: unlinking it would
// let existing holders and new callers lock different inodes.
func (s *Store) lockLifecycle(ctx context.Context) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(s.root, ".lifecycle.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open artifact lifecycle lock: %w", err)
	}

	for {
		errErr := ctx.Err()
		if errErr != nil {
			return nil, errors.Join(errErr, file.Close())
		}

		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return file, nil
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, errors.Join(fmt.Errorf("acquire artifact lifecycle lock: %w", err), file.Close())
		}

		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()

			return nil, errors.Join(ctx.Err(), file.Close())
		case <-timer.C:
		}
	}
}
