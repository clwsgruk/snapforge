package ledger

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// Options configures deterministic projection generation.
type Options struct {
	ApplicationVersion string
	// HoldAdmission records a monitor plan without reserving repairs or effects.
	HoldAdmission  bool
	DeferredRepair *databranch.DeferredRepair
	// OperatorActor is the server-verified handle used for human decisions.
	OperatorActor string
	Now           func() time.Time
}

func (o Options) withDefaults() Options {
	if o.ApplicationVersion == "" {
		o.ApplicationVersion = "dev"
	}

	if o.OperatorActor == "" {
		o.OperatorActor = operation.OperatorActor
	}

	if o.Now == nil {
		o.Now = time.Now
	}

	return o
}

type reduction struct {
	state           State
	changes         map[string]Record
	options         Options
	now             time.Time
	claims          []databranch.WorkItem
	producer        operation.Run
	stagedCandidate *operation.RepairCandidate
	monitorsChanged bool
}

func (r *reduction) finish() (Change, error) {
	if r.monitorsChanged {
		if err := putRecord(r.changes, databranch.ActiveMonitorsPath, r.state.ActiveMonitors); err != nil {
			return Change{}, err
		}

		if len(r.changes[databranch.ActiveMonitorsPath].Content) > databranch.MaxRecordBytes {
			return Change{}, fmt.Errorf("%w: active monitor index exceeds %d bytes", databranch.ErrInvalidRecord, databranch.MaxRecordBytes)
		}
	}

	if len(r.changes) == 0 {
		return Change{Dashboard: r.state.Dashboard}, nil
	}

	r.normalizeDashboard()
	r.state.Dashboard.GeneratedAt = r.now
	r.state.Dashboard.ApplicationVersion = r.options.ApplicationVersion
	r.state.Dashboard.Schedule = databranch.MonitorSchedule()

	if err := r.state.Dashboard.Validate(); err != nil {
		return Change{}, fmt.Errorf("validate regenerated dashboard: %w", err)
	}

	records := make([]Record, 0, len(r.changes))
	for _, record := range r.changes {
		records = append(records, record)
	}

	slices.SortFunc(records, func(left, right Record) int { return compareString(left.Path, right.Path) })

	return Change{Records: records, Dashboard: r.state.Dashboard}, nil
}

func (r *reduction) processEvent(event operation.Envelope) error {
	digest, err := databranch.EventDigest(event)
	if err != nil {
		return err
	}

	if receipt, ok := r.state.Events[event.EventID]; ok {
		if receipt.PayloadDigest != digest {
			return fmt.Errorf("%w: event %s", ErrEventConflict, event.EventID)
		}

		return nil
	}

	if err := event.Validate(); err != nil {
		return fmt.Errorf("validate event %s: %w", event.EventID, err)
	}

	if event.Kind == operation.KindClassify {
		event, err = r.checkClassificationEvent(event)
		if err != nil {
			return err
		}
	}

	accepted, err := r.applyEvent(event, digest)
	if err != nil {
		return fmt.Errorf("reduce event %s: %w", event.EventID, err)
	}

	if err := r.recordAudit(event, digest, accepted); err != nil {
		return fmt.Errorf("record event %s audit: %w", event.EventID, err)
	}

	return nil
}

func (r *reduction) applyEvent(event operation.Envelope, digest string) (bool, error) {
	if err := r.checkOperatorEvent(event); err != nil {
		return false, err
	}

	if event.Kind == operation.KindRepair && operation.UsesAutomaticRepairNamespace(event.OperationID) {
		record, exists := r.state.Operations[event.OperationID]
		if !exists || record.Operation.Subject != event.Subject || record.Operation.Lineage != event.Lineage ||
			event.RequestID != "" || event.OperationID != operation.AutomaticRepairAfter(event.Subject.Repository, event.Subject.FindingID, event.Lineage.RetryOf) {
			return false, fmt.Errorf("%w: automatic repair has no matching scan reservation", ErrBindingConflict)
		}
	}

	if event.Staging != nil {
		return r.applyRepairStaging(event, digest)
	}

	if event.RecoveryPhase == operation.RecoveryStage {
		return r.applyMissingStaging(event, digest)
	}

	changed, protected, err := r.applyOperation(event, digest)
	if err != nil {
		return false, err
	}

	if !protected && event.Measure != nil && event.Kind == operation.KindMeasure && event.Outcome == operation.OutcomeCompleted {
		record := databranch.MeasurementRecord{
			SchemaVersion: databranch.RecordSchemaVersion, EventID: event.EventID, PayloadDigest: digest,
			OperationID: event.OperationID, MeasuredAt: event.OccurredAt, RecordedAt: r.now, Measure: *event.Measure,
		}
		if err := putRecord(r.changes, databranch.MeasurementPath(event.Run.ID, event.Run.Attempt), record); err != nil {
			return false, err
		}

		latest := r.state.Dashboard.LatestMeasurement
		if latest == nil || !event.OccurredAt.Before(latest.MeasuredAt) {
			projected := databranch.NewMeasurement(event.OccurredAt, *event.Measure)
			r.state.Dashboard.LatestMeasurement = &projected
		}

		changed = true
	}

	if protected && !changed {
		return false, nil // A late generic failure cannot replace a terminal event.
	}

	if changed {
		if event.Kind == operation.KindRepair && event.OperatorRetryAllowed && event.Run != nil {
			r.deferReview(*event.Run, event.OperationID)
		}

		r.projectOperatorEvent(event)

		if err := r.reserveOperatorChild(event); err != nil {
			return false, err
		}

		if event.Classification != nil {
			r.projectClassification(event.Subject.Repository, event.Classification.Source, *event.Classification)
			r.projectScanActions()
		}

		r.projectOperatorControls()
	}

	return changed, nil
}

func (r *reduction) recordAudit(event operation.Envelope, digest string, accepted bool) error {
	action := string(event.Kind) + "." + string(event.Status)
	if event.Staging != nil {
		action = "repair.staging." + string(event.Status)
	}

	if !accepted {
		action = "terminal-event-protected"
	}

	actor := event.Actor
	if actor == "" && event.Kind == operation.KindDecision {
		actor = r.options.OperatorActor
	}

	if actor == "" {
		actor = "github-actions[bot]"
	}

	entry := databranch.AuditEntry{
		EventID: event.EventID, RecordedAt: r.now, OperationID: event.OperationID, Kind: event.Kind,
		Action: action, Repository: event.Subject.Repository, Actor: actor, Status: event.Status,
		Outcome: event.Outcome, RequestID: event.RequestID, Reason: event.Reason,
	}
	if event.Run != nil {
		run := *event.Run
		entry.Run = &run
		entry.URL = observation.FormatAttemptURL(run.Repository, run.ID, run.Attempt)
	}

	// Every verified event binds its identity, including protected no-ops.
	record := databranch.AuditRecord{SchemaVersion: databranch.RecordSchemaVersion, EventID: event.EventID, PayloadDigest: digest, Accepted: accepted, Entry: entry}
	r.state.Events[event.EventID] = record
	r.state.Dashboard.Audit = append(r.state.Dashboard.Audit, entry)

	return putRecord(r.changes, databranch.EventPath(event.EventID), record)
}

func cloneState(base State) (State, error) {
	encoded, err := base.Dashboard.Encode()
	if err != nil {
		return State{}, fmt.Errorf("validate base dashboard: %w", err)
	}

	dashboard, err := databranch.DecodeDashboard(encoded)
	if err != nil {
		return State{}, fmt.Errorf("clone base dashboard: %w", err)
	}

	state := NewState(base.Head, dashboard)

	state.ActiveMonitors = maps.Clone(base.ActiveMonitors)
	for id, reviews := range state.ActiveMonitors {
		reviews.Subjects = slices.Clone(reviews.Subjects)
		state.ActiveMonitors[id] = reviews
	}

	state.Operations = maps.Clone(base.Operations)
	state.Events = maps.Clone(base.Events)

	if state.Operations == nil {
		state.Operations = make(map[string]databranch.OperationRecord)
	}

	if state.Events == nil {
		state.Events = make(map[string]databranch.AuditRecord)
	}

	for _, projected := range dashboard.Operations {
		if _, ok := state.Operations[projected.ID]; ok {
			continue
		}

		record := databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: projected}
		if projected.Status.Terminal() {
			record.TerminalEventID = "recorded-terminal"
		}

		state.Operations[projected.ID] = record
	}

	return state, nil
}

func compareString(left, right string) int {
	switch {
	case left < right:
		return -1
	case left > right:
		return 1
	default:
		return 0
	}
}
