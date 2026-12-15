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

// ClientProvider returns a client with a fresh installation token for one poll.
type ClientProvider interface {
	Client(context.Context) (databranch.Client, error)
}

// ClientProviderFunc adapts a function to ClientProvider.
type ClientProviderFunc func(context.Context) (databranch.Client, error)

// Client calls f.
func (f ClientProviderFunc) Client(ctx context.Context) (databranch.Client, error) {
	return f(ctx)
}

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

	mu         sync.Mutex
	cached     *databranch.Revision
	stale      bool
	fetchError string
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

	s.mu.Lock()
	defer s.mu.Unlock()

	view, err := s.refresh(ctx)
	if err == nil {
		s.stale = false
		s.fetchError = ""

		return view, nil
	}

	diagnostic := operation.Diagnostic(err.Error())
	s.stale = s.cached != nil

	s.fetchError = diagnostic
	if s.cached == nil {
		return View{FetchError: diagnostic, MutationsEnabled: false}, fmt.Errorf("%w: %s", ErrNoSnapshot, diagnostic)
	}

	view = s.view(*s.cached)
	view.Stale = true
	view.FetchError = diagnostic
	view.MutationsEnabled = false

	return view, nil
}

// Cached returns the current in-memory state without contacting GitHub. Health
// checks use it so monitoring the process cannot amplify API requests.
func (s *Source) Cached() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached == nil {
		diagnostic := s.fetchError
		if diagnostic == "" {
			diagnostic = "snapshot has not been fetched"
		}

		return View{FetchError: diagnostic, MutationsEnabled: false}, ErrNoSnapshot
	}

	view := s.view(*s.cached)
	view.Stale = s.stale
	view.FetchError = s.fetchError
	view.MutationsEnabled = false

	return view, nil
}

func (s *Source) refresh(ctx context.Context) (View, error) {
	client, err := s.clients.Client(ctx)
	if err != nil {
		return View{}, fmt.Errorf("create GitHub read client: %w", err)
	}

	sha, err := s.reader.Resolve(ctx, client)
	if err != nil {
		return View{}, err
	}

	if s.cached != nil && s.cached.SHA == sha {
		return s.view(*s.cached), nil
	}

	revision, err := s.reader.ReadPinned(ctx, client, sha)
	if err != nil {
		return View{}, err
	}

	s.cached = &revision

	return s.view(revision), nil
}

// Historical reads a publisher-verified dashboard at sha without replacing the current head.
func (s *Source) Historical(ctx context.Context, sha string) (View, error) {
	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	client, err := s.clients.Client(ctx)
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
