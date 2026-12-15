// Package dashboard checks snapshot trust and dispatches authorized operator requests.
package dashboard

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// ErrNoSnapshot reports that the first successful snapshot has not loaded.
var ErrNoSnapshot = errors.New("no data-branch dashboard snapshot is available")

// ReadClient reads pinned snapshots and size-limited evidence.
type ReadClient interface {
	databranch.Client
	RawContentsBounded(context.Context, string, string, string, int64) ([]byte, error)
}

// ClientProvider returns a client with a fresh installation token for one poll.
type ClientProvider func(context.Context) (ReadClient, error)

// SourceOptions configures one repository's data-branch reader.
type SourceOptions struct {
	Repository   string
	StateRef     string
	SnapshotPath string
	Now          func() time.Time
}

// Source resolves the branch head on every poll and caches dashboard.json by
// commit SHA. Polls are serialized so concurrent browser requests cannot fetch
// the same revision more than once.
type Source struct {
	clients ClientProvider
	reader  databranch.Reader
	now     func() time.Time

	poll       sync.Mutex
	mu         sync.Mutex
	cached     *databranch.Revision
	fetchError string
	stale      bool
}

// NewSource constructs an empty data-branch snapshot cache.
func NewSource(clients ClientProvider, options SourceOptions) *Source {
	now := options.Now
	if now == nil {
		now = time.Now
	}

	return &Source{
		clients: clients, now: now,
		reader: databranch.Reader{Repository: options.Repository, StateRef: options.StateRef, SnapshotPath: options.SnapshotPath},
	}
}

// Current polls the data ref and returns the latest validated projection. A
// failed refresh returns a stale cached view; before the first success it
// returns ErrNoSnapshot with a distinct initial-fetch diagnostic.
func (s *Source) Current(ctx context.Context) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	s.poll.Lock()
	defer s.poll.Unlock()

	revision, err := s.refresh(ctx)
	s.mu.Lock()

	s.stale = err != nil
	if err == nil {
		s.cached = revision
		s.fetchError = ""
	} else {
		s.fetchError = operation.Diagnostic(err.Error())
	}
	s.mu.Unlock()

	return s.snapshot(true)
}

// Cached returns read-only health without waiting for the current GitHub poll.
func (s *Source) Cached() (View, error) { return s.snapshot(false) }

func (s *Source) snapshot(current bool) (View, error) {
	s.mu.Lock()
	cached, diagnostic, stale := s.cached, s.fetchError, s.stale
	s.mu.Unlock()

	if cached == nil {
		if diagnostic == "" {
			diagnostic = "snapshot has not been fetched"
		}

		return View{FetchError: diagnostic}, fmt.Errorf("%w: %s", ErrNoSnapshot, diagnostic)
	}

	view := s.view(*cached)
	view.Stale = stale
	view.FetchError = diagnostic
	view.MutationsEnabled = current && view.Trusted && !view.Stale

	return view, nil
}

// Only the active poll replaces the cached revision. Published revisions are immutable.
func (s *Source) refresh(ctx context.Context) (*databranch.Revision, error) {
	client, err := s.clients(ctx)
	if err != nil {
		return nil, fmt.Errorf("create GitHub read client: %w", err)
	}

	sha, err := s.reader.Resolve(ctx, client)
	if err != nil {
		return nil, err
	}

	if s.cached != nil && s.cached.SHA == sha {
		return s.cached, nil
	}

	revision, err := s.reader.ReadPinned(ctx, client, sha)
	if err != nil {
		return nil, err
	}

	return &revision, nil
}

// Historical reads a publisher-verified dashboard at sha without replacing the current head.
func (s *Source) Historical(ctx context.Context, sha string) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	client, err := s.clients(ctx)
	if err != nil {
		return View{}, err
	}

	revision, err := s.pinned(ctx, client, sha)
	if err != nil {
		return View{}, err
	}

	view := s.view(revision)

	view.MutationsEnabled = false
	for index := range view.AllowedControls {
		view.AllowedControls[index].Enabled = false
		view.AllowedControls[index].Reason = "Historical revisions are read-only"
	}

	return view, nil
}

func (s *Source) pinned(ctx context.Context, client databranch.Client, sha string) (databranch.Revision, error) {
	s.mu.Lock()
	cached := s.cached
	s.mu.Unlock()

	if cached != nil && cached.SHA == sha && cached.Trusted {
		return *cached, nil
	}

	if err := s.reader.VerifyCommit(ctx, client, sha); err != nil {
		return databranch.Revision{}, err
	}

	dashboard, err := s.reader.LoadPinned(ctx, client, sha)
	if err != nil {
		return databranch.Revision{}, err
	}

	return databranch.Revision{SHA: sha, Dashboard: dashboard, Trusted: true}, nil
}
