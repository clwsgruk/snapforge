// Package ledger reduces operation envelopes into data-branch records and
// publishes record and dashboard changes as one Git commit.
package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var errReducerLoader = errors.New("ledger reducer requires a state loader")

// Head identifies the refs/heads/data commit a reduction is based on.
type Head struct {
	CommitSHA string
	TreeSHA   string
}

// Record is one file written to the data branch, at a path chosen by the
// reducer rather than by the producer of an event.
type Record struct {
	Path    string
	Content []byte
	Binary  bool
}

// Change is the content of one publisher commit: the changed records, the
// regenerated projection and the event IDs the commit acknowledges.
type Change struct {
	Records      []Record
	Dashboard    databranch.Dashboard
	Acknowledged []string
	Cursor       *PublicationCursor
}

// Empty reports whether every event was already acknowledged at the base and
// no records or projection need to be committed.
func (c Change) Empty() bool { return len(c.Records) == 0 }

// State is the reducer's view of one data-branch head. The loader fetches the
// dashboard and only operation, scan and audit records relevant to the input
// events; immutable records not in these maps remain in the base Git tree.
type State struct {
	Head        Head
	Dashboard   databranch.Dashboard
	Operations  map[string]databranch.OperationRecord
	Scans       map[string]ScanRecord
	ScanBatches map[string]ScanBatchRecord
	Events      map[string]databranch.AuditRecord
	Cursor      *PublicationCursor
}

// NewState returns a mutable reduction base around dashboard with non-nil indexes.
func NewState(head Head, dashboard databranch.Dashboard) State {
	return State{
		Head:        head,
		Dashboard:   dashboard,
		Operations:  make(map[string]databranch.OperationRecord),
		Scans:       make(map[string]ScanRecord),
		ScanBatches: make(map[string]ScanBatchRecord),
		Events:      make(map[string]databranch.AuditRecord),
	}
}

// Loader reads the coherent state at head for events. Implementations must
// fetch the dashboard and all returned records at the same commit SHA.
type Loader interface {
	Load(ctx context.Context, head Head, events []operation.Envelope) (State, error)
}

// LoaderFunc adapts a function to Loader.
type LoaderFunc func(context.Context, Head, []operation.Envelope) (State, error)

// Load calls f(ctx, head, events).
func (f LoaderFunc) Load(ctx context.Context, head Head, events []operation.Envelope) (State, error) {
	return f(ctx, head, events)
}

// Reducer folds validated envelopes not yet seen at head into one Change.
// Envelopes already recorded with the same event ID and digest are
// acknowledged without new records; a conflicting payload for a known event
// ID is an error. Reduce has no side effects outside its result.
type Reducer interface {
	Reduce(ctx context.Context, head Head, events []operation.Envelope) (Change, error)
}

// BranchReducer loads and reduces a branch head. Reloading and calling Reduce
// again with the same envelopes after contention preserves every unseen event.
type BranchReducer struct {
	Loader  Loader
	Options Options
}

// Reduce loads the current head and applies all unseen envelopes.
func (r BranchReducer) Reduce(ctx context.Context, head Head, events []operation.Envelope) (Change, error) {
	if r.Loader == nil {
		return Change{}, errReducerLoader
	}

	state, err := r.Loader.Load(ctx, head, events)
	if err != nil {
		return Change{}, fmt.Errorf("load ledger head %s: %w", head.CommitSHA, err)
	}

	return Apply(state, events, r.Options)
}

// EmptyDashboard returns the valid projection used to bootstrap the data-only
// root commit. It contains no imported SQLite or DBOS state.
func EmptyDashboard(version string, generatedAt time.Time) databranch.Dashboard {
	if version == "" {
		version = "dev"
	}

	return databranch.Dashboard{
		SchemaVersion:      databranch.DashboardSchemaVersion,
		InitializedAt:      generatedAt.UTC(),
		GeneratedAt:        generatedAt.UTC(),
		ApplicationVersion: version,
		Schedule:           databranch.MonitorSchedule(),
		Observations:       databranch.EmptySnapshot(),
		Coverage:           []databranch.RepositoryCoverage{},
		Findings:           []observation.Finding{},
		Classifications:    []observation.Classification{},
		Operations:         []databranch.Operation{},
		PendingActions:     []databranch.PendingAction{},
		AllowedControls:    []databranch.Control{},
		Settings:           make(map[string]json.RawMessage),
		Quarantined:        []databranch.QuarantineEntry{},
		Audit:              []databranch.AuditEntry{},
	}
}
