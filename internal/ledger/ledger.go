// Package ledger reduces operation envelopes into data-branch records and
// publishes record and dashboard changes as one Git commit.
package ledger

import (
	"encoding/json"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
)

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
	Records   []Record
	Dashboard databranch.Dashboard
}

// Empty reports whether every event was already acknowledged at the base and
// no records or projection need to be committed.
func (c Change) Empty() bool { return len(c.Records) == 0 }

// State is the reducer's view of one data-branch head. The loader fetches the
// dashboard and only operation, scan and audit records relevant to the input
// events; immutable records not in these maps remain in the base Git tree.
type State struct {
	Head       Head
	Dashboard  databranch.Dashboard
	Operations map[string]databranch.OperationRecord
	Events     map[string]databranch.AuditRecord
}

// NewState returns a mutable reduction base around dashboard with non-nil indexes.
func NewState(head Head, dashboard databranch.Dashboard) State {
	return State{
		Head:       head,
		Dashboard:  dashboard,
		Operations: make(map[string]databranch.OperationRecord),
		Events:     make(map[string]databranch.AuditRecord),
	}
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
		Audit:              []databranch.AuditEntry{},
	}
}
