// Package artifact stores large execution outputs outside the workflow journal.
package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	errMissingExecutionID       = errors.New("artifact execution ID is required")
	errMissingStoreDependencies = errors.New("explicit artifact root and metadata store are required")
	errIncompleteArtifact       = errors.New("artifact execution, repository, and kind are required")
	errInvalidSizeLimit         = errors.New("artifact size limit must be positive")
	errArtifactTooLarge         = errors.New("artifact exceeds size limit")
	errInvalidArtifactPath      = errors.New("artifact metadata contains an invalid path")
)

const (
	// DefaultCapacity is the initial artifact storage ceiling.
	DefaultCapacity int64 = 10 * 1024 * 1024 * 1024
	// DefaultWarningRatio is the capacity ratio at which operators should be warned.
	DefaultWarningRatio = 0.80
	// DefaultCleanupRatio is the capacity ratio at which quota cleanup begins.
	DefaultCleanupRatio = 0.90
)

// Record describes one content-addressed execution artifact.
type Record struct {
	Reference   string    `json:"reference"`
	ExecutionID string    `json:"execution_id"`
	Repository  string    `json:"repository"`
	Kind        string    `json:"kind"`
	SHA256      string    `json:"sha256"`
	Size        int64     `json:"size"`
	Path        string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Pinned      bool      `json:"pinned"`
}

// Metadata persists artifact records and returns garbage-collection candidates.
type Metadata interface {
	RecordArtifact(context.Context, Record) error
	Artifact(context.Context, string) (Record, error)
	ArtifactUsage(context.Context) (int64, error)
	ExpiredArtifacts(context.Context, time.Time, int) ([]Record, error)
	OldestUnpinnedArtifacts(context.Context, int) ([]Record, error)
	DeleteArtifact(context.Context, string) error
	SetExecutionArtifactRetention(context.Context, string, bool, time.Time) error
}

// RetainExecution updates every artifact linked to an execution as proposal state changes.
func (s *Store) RetainExecution(ctx context.Context, executionID string, pinned bool, expiresAt time.Time) error {
	if executionID == "" {
		return errMissingExecutionID
	}

	lock, err := s.lockLifecycle(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = lock.Close() }() // Closing releases the advisory lock; no buffered data is written.

	return s.metadata.SetExecutionArtifactRetention(ctx, executionID, pinned, expiresAt)
}

// Store manages a local content-addressed artifact directory.
type Store struct {
	root     string
	metadata Metadata
	capacity int64
}

// New returns an artifact store rooted outside git.
func New(root string, metadata Metadata, capacity int64) (*Store, error) {
	if root == "" || root == "." || metadata == nil {
		return nil, errMissingStoreDependencies
	}

	if capacity <= 0 {
		capacity = DefaultCapacity
	}

	root = filepath.Clean(root)

	mkdirAllErr := os.MkdirAll(filepath.Join(root, "sha256"), 0o750)
	if mkdirAllErr != nil {
		return nil, fmt.Errorf("create artifact store: %w", mkdirAllErr)
	}

	return &Store{root: root, metadata: metadata, capacity: capacity}, nil
}

// Put stores a bounded stream and records its retention metadata. If recording
// fails after publication, the blob remains: it may already serve another owner.
// Retrying the same content can record it; unrecorded blobs are not GC candidates
// and are not included in metadata usage.
func (s *Store) Put(ctx context.Context, record Record, reader io.Reader, maxBytes int64) (Record, error) {
	if record.ExecutionID == "" || record.Repository == "" || record.Kind == "" {
		return Record{}, errIncompleteArtifact
	}

	if maxBytes <= 0 {
		return Record{}, errInvalidSizeLimit
	}

	temporary, err := os.CreateTemp(s.root, ".artifact-*")
	if err != nil {
		return Record{}, fmt.Errorf("create artifact temporary file: %w", err)
	}

	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }() // The final rename removes the temporary path on success.

	hash := sha256.New()

	readLimit := maxBytes
	if readLimit < math.MaxInt64 {
		readLimit++ // Read one extra byte to detect streams exceeding the limit.
	}

	written, copyErr := io.Copy(io.MultiWriter(temporary, hash), io.LimitReader(reader, readLimit))
	closeErr := temporary.Close()

	joinErr := errors.Join(copyErr, closeErr)
	if joinErr != nil {
		return Record{}, fmt.Errorf("write artifact: %w", joinErr)
	}

	if written > maxBytes {
		return Record{}, fmt.Errorf("%w: maximum %d bytes", errArtifactTooLarge, maxBytes)
	}
	// Temporary copies are not GC candidates. Only publishing their content and
	// retention must exclude collection; large reads must not block artifact views.
	lock, err := s.lockLifecycle(ctx)
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = lock.Close() }() // Closing releases the advisory lock; no buffered data is written.

	digest := hex.EncodeToString(hash.Sum(nil))
	directory := filepath.Join(s.root, "sha256", digest[:2])

	mkdirAllErr := os.MkdirAll(directory, 0o750)
	if mkdirAllErr != nil {
		return Record{}, fmt.Errorf("create artifact shard: %w", mkdirAllErr)
	}

	finalPath := filepath.Join(directory, digest)

	renameErr := os.Rename(temporaryPath, finalPath)
	if renameErr != nil && !errors.Is(renameErr, os.ErrExist) {
		return Record{}, fmt.Errorf("publish artifact: %w", renameErr)
	}

	chmodErr := os.Chmod(finalPath, 0o640)
	if chmodErr != nil {
		return Record{}, fmt.Errorf("set artifact permissions: %w", chmodErr)
	}

	record.SHA256, record.Size, record.Path = digest, written, finalPath

	record.Reference = "artifact://sha256/" + digest
	if record.CreatedAt.IsZero() {
		record.CreatedAt = time.Now().UTC()
	}

	recordArtifactErr := s.metadata.RecordArtifact(ctx, record)
	if recordArtifactErr != nil {
		return Record{}, fmt.Errorf("record artifact metadata: %w", recordArtifactErr)
	}

	return record, nil
}

// Open returns a verified local artifact stream and metadata.
func (s *Store) Open(ctx context.Context, reference string) (*os.File, Record, error) {
	lock, err := s.lockLifecycle(ctx)
	if err != nil {
		return nil, Record{}, err
	}
	defer func() { _ = lock.Close() }() // The returned descriptor remains valid if later collection unlinks its path.

	record, err := s.metadata.Artifact(ctx, reference)
	if err != nil {
		return nil, Record{}, err
	}

	if !strings.HasPrefix(reference, "artifact://sha256/") || filepath.Clean(record.Path) != record.Path || !pathWithin(s.root, record.Path) {
		return nil, Record{}, errInvalidArtifactPath
	}

	file, err := os.Open(record.Path)
	if err != nil {
		return nil, Record{}, fmt.Errorf("open artifact: %w", err)
	}

	return file, record, nil
}

// Collect processes at most 1000 expired and 1000 oldest unpinned candidates per
// call. It may succeed above the capacity cleanup threshold when its batch is
// exhausted or remaining artifacts are pinned. Repeated calls process remaining
// eligible candidates; pinned artifacts cannot be reclaimed by collection.
// Files are removed before metadata. A metadata deletion failure leaves a
// missing-file row that a later collection can delete, and is not counted in the
// returned number of completed deletions.
func (s *Store) Collect(ctx context.Context) (int, error) {
	lock, err := s.lockLifecycle(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = lock.Close() }() // Closing releases the advisory lock; no buffered data is written.

	removed := 0

	expired, err := s.metadata.ExpiredArtifacts(ctx, time.Now().UTC(), 1000)
	if err != nil {
		return 0, err
	}

	for _, record := range expired {
		removeErr := s.remove(ctx, record)
		if removeErr != nil {
			return removed, removeErr
		}

		removed++
	}

	usage, err := s.metadata.ArtifactUsage(ctx)
	if err != nil {
		return removed, err
	}

	cleanupAt := int64(float64(s.capacity) * DefaultCleanupRatio)
	if usage <= cleanupAt {
		return removed, nil
	}

	target := int64(float64(s.capacity) * DefaultWarningRatio)

	candidates, err := s.metadata.OldestUnpinnedArtifacts(ctx, 1000)
	if err != nil {
		return removed, err
	}

	for _, record := range candidates {
		if usage <= target {
			break
		}

		removeErr2 := s.remove(ctx, record)
		if removeErr2 != nil {
			return removed, removeErr2
		}

		usage -= record.Size
		removed++
	}

	return removed, nil
}

func (s *Store) remove(ctx context.Context, record Record) error {
	if pathWithin(s.root, record.Path) {
		removeErr := os.Remove(record.Path)
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return fmt.Errorf("remove artifact: %w", removeErr)
		}
	}

	return s.metadata.DeleteArtifact(ctx, record.Reference)
}

func pathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)

	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
