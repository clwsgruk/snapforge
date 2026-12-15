package ledger

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
)

// Head identifies the refs/heads/data commit a reduction is based on.
type Head struct {
	CommitSHA string
	TreeSHA   string
}

// Record is a data file whose path the reducer chooses independently of the producer.
type Record struct {
	Path    string
	Content []byte
	Binary  bool
}

// Change holds the records and dashboard for one publisher commit.
type Change struct {
	Records   []Record
	Dashboard databranch.Dashboard
}

// Empty reports whether publication can skip the commit.
func (c Change) Empty() bool { return len(c.Records) == 0 }

// State holds the dashboard and records needed to reduce events at one head.
// Unloaded records remain in the base Git tree.
type State struct {
	Head           Head
	Dashboard      databranch.Dashboard
	ActiveMonitors map[int64]databranch.MonitorReviews
	Operations     map[string]databranch.OperationRecord
	Events         map[string]databranch.AuditRecord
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

// EmptyDashboard creates the initial checkpoint for a parentless data commit.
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
		Audit:              []databranch.AuditEntry{},
	}
}
