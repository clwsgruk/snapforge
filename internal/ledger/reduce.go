package ledger

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// Options configures deterministic projection generation.
type Options struct {
	ApplicationVersion string
	// HoldAdmission records a monitor plan without reserving repairs or effects.
	HoldAdmission bool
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
	state   State
	changes map[string]Record
	options Options
	now     time.Time
	direct  bool
	claims  []databranch.WorkItem
}

// Apply reduces events against an in-memory coherent branch state. It performs
// no I/O and returns no partial Change on error. Duplicate event IDs with the
// same canonical digest are acknowledged without a commit; conflicting reuse
// is rejected. New audit records and every changed projection are returned for
// one atomic publisher commit.
func Apply(base State, events []operation.Envelope, options Options) (Change, error) {
	options = options.withDefaults()

	state, err := cloneState(base)
	if err != nil {
		return Change{}, err
	}

	ordered := slices.Clone(events)
	slices.SortStableFunc(ordered, func(left, right operation.Envelope) int {
		if compared := left.OccurredAt.Compare(right.OccurredAt); compared != 0 {
			return compared
		}

		return compareString(left.EventID, right.EventID)
	})

	r := reduction{state: state, changes: make(map[string]Record), options: options, now: options.Now().UTC()}
	acknowledged := make([]string, 0, len(ordered))

	for _, event := range ordered {
		checkpoint, err := cloneState(r.state)
		if err != nil {
			return Change{}, err
		}

		changesBefore := maps.Clone(r.changes)

		acknowledgedID, digest, err := r.processEvent(event)
		if err != nil {
			r.state = checkpoint
			r.changes = changesBefore

			input := QuarantineInput{
				EventID: event.EventID, OperationID: event.OperationID, Kind: event.Kind,
				Run: event.Run, Actor: event.Actor, OccurredAt: event.OccurredAt, Reason: err.Error(),
			}
			if quarantineErr := r.recordQuarantine(input, digest); quarantineErr != nil {
				return Change{}, quarantineErr
			}

			acknowledged = append(acknowledged, event.EventID)

			continue
		}

		acknowledged = append(acknowledged, acknowledgedID)
	}

	return r.finish(acknowledged)
}

func (r *reduction) finish(acknowledged []string) (Change, error) {
	if len(r.changes) == 0 {
		return Change{Dashboard: r.state.Dashboard, Acknowledged: acknowledged, Cursor: r.state.Cursor}, nil
	}

	r.normalizeDashboard()
	r.state.Dashboard.GeneratedAt = r.now
	r.state.Dashboard.ApplicationVersion = r.options.ApplicationVersion

	if err := r.state.Dashboard.Validate(); err != nil {
		return Change{}, fmt.Errorf("validate regenerated dashboard: %w", err)
	}

	records := make([]Record, 0, len(r.changes))
	for _, record := range r.changes {
		records = append(records, record)
	}

	slices.SortFunc(records, func(left, right Record) int { return compareString(left.Path, right.Path) })

	return Change{Records: records, Dashboard: r.state.Dashboard, Acknowledged: acknowledged, Cursor: r.state.Cursor}, nil
}

func (r *reduction) processEvent(event operation.Envelope) (string, string, error) {
	digest, err := databranch.EventDigest(event)
	if err != nil {
		return event.EventID, "", err
	}

	if receipt, ok := r.state.Events[event.EventID]; ok {
		if receipt.PayloadDigest != digest {
			return event.EventID, digest, fmt.Errorf("%w: event %s", ErrEventConflict, event.EventID)
		}

		return event.EventID, digest, nil
	}

	if !r.direct && event.RecoveryPhase != "" {
		return event.EventID, digest, fmt.Errorf("%w: claimed recovery requires protected maintenance", ErrBindingConflict)
	}

	if record, ok := r.state.Operations[event.OperationID]; ok && record.Operation.Owner != nil && !r.direct {
		return event.EventID, digest, fmt.Errorf("%w: owned operation requires direct publication", ErrBindingConflict)
	}

	if err := event.Validate(); err != nil {
		return event.EventID, digest, fmt.Errorf("validate event %s: %w", event.EventID, err)
	}

	if event.Kind == operation.KindClassify {
		event, err = r.checkClassificationEvent(event)
		if err != nil {
			return event.EventID, digest, err
		}
	}

	accepted, err := r.applyEvent(event, digest)
	if err != nil {
		return event.EventID, digest, fmt.Errorf("reduce event %s: %w", event.EventID, err)
	}

	if err := r.recordAudit(event, digest, accepted); err != nil {
		return event.EventID, digest, fmt.Errorf("record event %s audit: %w", event.EventID, err)
	}

	return event.EventID, digest, nil
}

func (r *reduction) applyEvent(event operation.Envelope, digest string) (bool, error) {
	if err := r.checkOperatorEvent(event); err != nil {
		return false, err
	}

	if event.Kind == operation.KindRepair && operation.UsesAutomaticRepairNamespace(event.OperationID) {
		record, exists := r.state.Operations[event.OperationID]
		if !exists || record.Operation.Subject != event.Subject || record.Operation.Lineage != event.Lineage ||
			event.RequestID != "" || event.OperationID != operation.AutomaticRepairID(event.Subject.Repository, event.Subject.FindingID) {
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

	if event.Scan != nil && (event.Outcome == operation.OutcomeCompleted || event.Outcome == operation.OutcomeScanIncomplete || event.Outcome == operation.OutcomeInventoryUnavailable) {
		if err := r.applyScan(event, digest); err != nil {
			return false, err
		}

		changed = true
	}

	if event.ScanBatch != nil {
		if err := r.applyScanBatch(event, digest); err != nil {
			return false, err
		}

		changed = true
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
		r.projectOperatorEvent(event)

		if err := r.reserveOperatorChild(event); err != nil {
			return false, err
		}

		if event.Classification != nil {
			r.projectClassification(event.Subject.Repository, *event.Classification)
			r.projectScanActions()

			if !r.direct {
				if err := r.reserveLegacyClassifiedWork(event); err != nil {
					return false, err
				}
			}
		}

		if event.Scan != nil || event.ScanBatch != nil {
			r.projectScanActions()

			if err := r.reserveScannedEffects(event); err != nil {
				return false, err
			}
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
		entry.URL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", run.Repository, run.ID, run.Attempt)
	}

	// Valid transitions, including protected no-ops, are accepted for dedupe.
	// Only quarantined inputs have accepted:false and never enter this index.
	record := databranch.AuditRecord{SchemaVersion: databranch.RecordSchemaVersion, EventID: event.EventID, PayloadDigest: digest, Accepted: true, Entry: entry}
	r.state.Events[event.EventID] = record
	r.state.Dashboard.Audit = append(r.state.Dashboard.Audit, entry)

	return putAuditRecords(r.changes, event, record)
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
	if base.Cursor != nil {
		cursor := *base.Cursor
		state.Cursor = &cursor
	}

	state.Operations = maps.Clone(base.Operations)
	state.Scans = maps.Clone(base.Scans)
	state.ScanBatches = maps.Clone(base.ScanBatches)
	state.Events = maps.Clone(base.Events)

	if state.Operations == nil {
		state.Operations = make(map[string]databranch.OperationRecord)
	}

	if state.Scans == nil {
		state.Scans = make(map[string]ScanRecord)
	}

	if state.ScanBatches == nil {
		state.ScanBatches = make(map[string]ScanBatchRecord)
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

var _ Reducer = BranchReducer{}

func (r *reduction) reserveLegacyClassifiedWork(event operation.Envelope) error {
	if err := r.reserveClassifiedRepair(event.Subject.Repository, *event.Classification); err != nil {
		return err
	}

	return r.reserveCurrentEffects(event.Subject)
}
