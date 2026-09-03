// Package state persists and retrieves monitor snapshots.
package state

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/jsonfile"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

// Store manages monitor state rooted at one explicit directory.
type Store struct {
	root string
}

// New creates a state store rooted at root.
func New(root string) (*Store, error) {
	if root == "" || root == "." {
		return nil, errors.New("state directory must be explicit")
	}
	if err := os.MkdirAll(filepath.Join(root, "snapshots"), 0o750); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

// Root returns the store's root directory.
func (s *Store) Root() string {
	return s.root
}

// LatestSnapshot returns the newest persisted snapshot.
func (s *Store) LatestSnapshot(_ context.Context) (snapshot.Snapshot, error) {
	directory := filepath.Join(s.root, "snapshots")
	entries, err := os.ReadDir(directory)
	if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("read snapshots: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return snapshot.Snapshot{}, snapshot.ErrNoSnapshot
	}
	sort.Strings(names)
	return readSnapshot(filepath.Join(directory, names[len(names)-1]))
}

// SaveSnapshot atomically persists snapshot and returns its path.
func (s *Store) SaveSnapshot(_ context.Context, snapshot snapshot.Snapshot) (string, error) {
	if snapshot.CollectedAt == "" {
		return "", errors.New("snapshot collected_at is required")
	}
	collected := strings.NewReplacer(":", "-", "/", "-").Replace(snapshot.CollectedAt)
	name := collected + "-saved-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".json"
	path := filepath.Join(s.root, "snapshots", name)
	if err := jsonfile.Write(path, snapshot, 0o640); err != nil {
		return "", err
	}
	return path, nil
}

func readSnapshot(path string) (snapshot.Snapshot, error) {
	var value snapshot.Snapshot
	if err := jsonfile.Read(path, &value); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return snapshot.Snapshot{}, snapshot.ErrNoSnapshot
		}
		return snapshot.Snapshot{}, err
	}
	return value, nil
}
