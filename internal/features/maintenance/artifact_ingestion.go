package maintenance

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
)

var (
	errRelativeOutputRoot         = errors.New("output root must be absolute")
	errInvalidOutputRoot          = errors.New("output root must be an existing directory without symlinks")
	errArtifactOutsideOutput      = errors.New("artifact path is outside its execution output")
	errInvalidArtifactFile        = errors.New("artifact output must be a regular file, not a symlink or device")
	errNonRegularArtifact         = errors.New("artifact output is not a regular file")
	errInvalidValidationDirectory = errors.New("validation output must be a directory, not a symlink")
)

type artifactFile struct {
	Kind      string
	Root      string
	Path      string
	Limit     int64
	ExpiresAt time.Time
}

func (s *Service) putFile(ctx context.Context, input remediationInput, source artifactFile) (artifact.Record, error) {
	file, err := openArtifactOutput(source.Root, source.Path)
	if err != nil {
		return artifact.Record{}, fmt.Errorf("open %s output: %w", source.Kind, err)
	}
	defer func() { _ = file.Close() }() // Put consumes the bounded stream before return.

	return s.artifacts.Put(ctx, artifact.Record{
		ExecutionID: input.Classification.ID, Repository: input.Finding.Repository,
		Kind: source.Kind, ExpiresAt: source.ExpiresAt, Pinned: source.ExpiresAt.IsZero(),
	}, file, source.Limit)
}

func outputRoot(directory string) (*os.Root, error) {
	if !filepath.IsAbs(directory) {
		return nil, errRelativeOutputRoot
	}

	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil || resolved != filepath.Clean(directory) {
		return nil, errInvalidOutputRoot
	}

	return os.OpenRoot(directory)
}

func openArtifactOutput(directory, path string) (*os.File, error) {
	root, err := outputRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }() // The returned file owns its descriptor.

	name, err := filepath.Rel(directory, path)
	if err != nil || !filepath.IsLocal(name) {
		return nil, errArtifactOutsideOutput
	}

	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errInvalidArtifactFile
	}
	// Nonblocking and no-follow also reject a FIFO/symlink swapped after Lstat.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}

	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(errNonRegularArtifact, err, file.Close())
	}

	return file, nil
}

func prepareValidationOutput(directory string) (string, error) {
	root, err := outputRoot(directory)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }() // Directory checks complete before return.

	mkdirErr := root.Mkdir("validation", 0o770)
	if mkdirErr != nil && !errors.Is(mkdirErr, fs.ErrExist) {
		return "", mkdirErr
	}

	info, err := root.Lstat("validation")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errInvalidValidationDirectory
	}
	// The application's umask may remove group write access at creation.
	// The host runner needs that access and must inherit the shared group.
	chmodErr := root.Chmod("validation", 0o770|os.ModeSetgid)
	if chmodErr != nil {
		return "", fmt.Errorf("set shared validation output permissions: %w", chmodErr)
	}

	return filepath.Join(directory, "validation"), nil
}
