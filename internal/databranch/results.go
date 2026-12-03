package databranch

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ResultPhase names the trusted producer job's role in an outer workflow run.
type ResultPhase string

// Direct publication phases bind an artifact to the producing job role.
const (
	PhaseScan     ResultPhase = "scan"
	PhaseClassify ResultPhase = "classify"
	PhaseRepair   ResultPhase = "repair"
	PhaseStage    ResultPhase = "stage"
	PhaseEffect   ResultPhase = "effect"
	PhaseDecision ResultPhase = "decision"
	PhaseMeasure  ResultPhase = "measure"
	// PhaseRecovery is reserved for the protected maintenance worker.
	PhaseRecovery ResultPhase = "recovery"
)

// ResultHandoff comes from a trusted job dependency. The operation and phase
// come from the caller's plan independently of the producer's upload outputs.
type ResultHandoff struct {
	ArtifactID    int64       `json:"artifact_id"`
	PayloadDigest string      `json:"payload_digest"`
	OperationID   string      `json:"operation_id"`
	Phase         ResultPhase `json:"phase"`
	RunID         int64       `json:"run_id"`
	RunAttempt    int         `json:"run_attempt"`
}

// Validate checks trusted producer coordinates and the exact artifact digest.
func (h ResultHandoff) Validate() error {
	if h.ArtifactID <= 0 || h.RunID <= 0 || h.RunAttempt <= 0 || !operation.ValidIdentifier(h.OperationID) ||
		!operation.ValidPayloadDigest(h.PayloadDigest) || h.Phase.Kind() == "" {
		return fmt.Errorf("%w: invalid trusted job handoff", ErrInvalidRecord)
	}

	return nil
}

// Kind gives the worker operation for a publishing phase.
func (p ResultPhase) Kind() operation.Kind {
	switch p {
	case PhaseScan:
		return operation.KindScan
	case PhaseClassify:
		return operation.KindClassify
	case PhaseRepair, PhaseStage:
		return operation.KindRepair
	case PhaseEffect:
		return operation.KindApply
	case PhaseDecision:
		return operation.KindDecision
	case PhaseMeasure:
		return operation.KindMeasure
	default:
		return ""
	}
}

// WorkItem identifies one reserved operation in an Actions matrix.
type WorkItem struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Route      string `json:"route"`
}

// Matrix is the bounded set of jobs the publisher admitted.
type Matrix struct {
	Include []WorkItem `json:"include"`
}

// ResultReceipt is the durable result of publishing one trusted handoff.
// CommitSHA is resolved from the immutable record's creation commit.
type ResultReceipt struct {
	SchemaVersion   string            `json:"schema_version"`
	Handoff         ResultHandoff     `json:"handoff"`
	EventID         string            `json:"event_id"`
	Outcome         operation.Outcome `json:"outcome"`
	Accepted        bool              `json:"accepted"`
	ChildID         string            `json:"child_id,omitempty"`
	Classifications Matrix            `json:"classifications"`
	CommitSHA       string            `json:"commit_sha,omitempty"`
}

// ReceiptPath locates an immutable result at its original producing attempt.
func (h ResultHandoff) ReceiptPath() string {
	return fmt.Sprintf("runs/%d/attempts/%d/results/%s/%s.json", h.RunID, h.RunAttempt, h.Phase, h.OperationID)
}

// MonitorPlan is the durable admission decision for one monitor run.
type MonitorPlan struct {
	SchemaVersion  string               `json:"schema_version"`
	Owner          operation.ClaimOwner `json:"owner"`
	Repairs        Matrix               `json:"repairs"`
	Effects        Matrix               `json:"effects"`
	Held           *Matrix              `json:"held,omitempty"`
	DeferredRepair *DeferredRepair      `json:"deferred_repair,omitempty"`
	AlreadyOwned   int                  `json:"already_owned"`
	Deferred       int                  `json:"deferred"`
	MissingVerdict int                  `json:"missing_verdict"`
	CommitSHA      string               `json:"commit_sha,omitempty"`
}

// RecoveryReceipt reports the bounded inspection and its accepted fallbacks.
// Empty sweeps return the inspected head and make no data ref update.
type RecoveryReceipt struct {
	SchemaVersion string        `json:"schema_version"`
	Recorder      operation.Run `json:"recorder"`
	InspectedHead string        `json:"inspected_head"`
	Outstanding   int           `json:"outstanding"`
	Awaiting      int           `json:"awaiting"`
	LookupIssues  int           `json:"lookup_issues"`
	EventIDs      []string      `json:"event_ids"`
	CommitSHA     string        `json:"commit_sha,omitempty"`
}

// DecodeResultReceipt validates the receipt against the expected publishing coordinates.
// The producer digest and artifact ID, when supplied, must also match.
func DecodeResultReceipt(data []byte, want ResultHandoff) (ResultReceipt, error) {
	var receipt ResultReceipt
	if err := DecodeRecord(data, &receipt); err != nil {
		return ResultReceipt{}, err
	}

	h := receipt.Handoff
	if receipt.SchemaVersion != RecordSchemaVersion || receipt.CommitSHA != "" || h.Validate() != nil || !operation.ValidIdentifier(receipt.EventID) ||
		h.Phase != want.Phase || h.OperationID != want.OperationID || h.RunID != want.RunID || h.RunAttempt != want.RunAttempt ||
		(want.ArtifactID != 0 && h.ArtifactID != want.ArtifactID) || (want.PayloadDigest != "" && h.PayloadDigest != want.PayloadDigest) {
		return ResultReceipt{}, fmt.Errorf("%w: result differs from expected handoff at %s", ErrInvalidRecord, want.ReceiptPath())
	}

	return receipt, nil
}

// DecodeMonitorPlan binds a stored admission to its controller run and limits.
func DecodeMonitorPlan(data []byte, run operation.Run) (MonitorPlan, error) {
	var plan MonitorPlan
	if err := DecodeRecord(data, &plan); err != nil {
		return MonitorPlan{}, err
	}

	if plan.SchemaVersion != RecordSchemaVersion || plan.CommitSHA != "" || plan.Owner.Validate() != nil || !plan.Owner.Owns(run) ||
		!plan.validWork() {
		return MonitorPlan{}, fmt.Errorf("%w: invalid monitor plan for run %d", ErrInvalidRecord, run.ID)
	}

	return plan, nil
}

// validWork checks the actual and preview matrices against the same work limits.
func (p MonitorPlan) validWork() bool {
	repairs, effects := p.Repairs.Include, p.Effects.Include
	if repairs == nil || effects == nil || len(repairs) > MaxRepairs || len(effects) > MaxEffects || p.AlreadyOwned < 0 || p.Deferred < 0 || p.MissingVerdict < 0 {
		return false
	}

	var held []WorkItem

	if p.Held != nil {
		if p.Held.Include == nil || len(repairs)+len(effects) != 0 || len(p.Held.Include) > MaxRepairs+MaxEffects {
			return false
		}

		held = p.Held.Include
	}

	ids := make(map[string]bool)
	repairCount, effectCount := 0, 0

	groups := []struct {
		items       []WorkItem
		allowRepair bool
		allowEffect bool
	}{
		{items: repairs, allowRepair: true},
		{items: effects, allowEffect: true},
		{items: held, allowRepair: true, allowEffect: true},
	}
	for _, group := range groups {
		for _, item := range group.items {
			if !operation.ValidIdentifier(item.ID) || !operation.ValidRepository(item.Repository) || ids[item.ID] {
				return false
			}

			ids[item.ID] = true
			switch {
			case group.allowRepair && item.Route == string(operation.KindRepair):
				repairCount++
			case group.allowEffect && operation.AutomaticEffectAction(operation.Action(item.Route)):
				effectCount++
			default:
				return false
			}
		}
	}

	if d := p.DeferredRepair; d != nil && (!d.valid() || p.Deferred < 1 || ids[d.OperationID]) {
		return false
	}

	return repairCount <= MaxRepairs && effectCount <= MaxEffects
}

// MaxRepairs and MaxEffects bound the work reserved in a single monitor run.
const (
	MaxRepairs = 5
	MaxEffects = 10
)

// MaxRecoveryEvents bounds provisional events published by a single maintenance attempt.
const MaxRecoveryEvents = 50

// DecodeRecoveryReceipt verifies the immutable result of a maintenance attempt.
func DecodeRecoveryReceipt(data []byte, recorder operation.Run) (RecoveryReceipt, error) {
	var receipt RecoveryReceipt
	if err := DecodeRecord(data, &receipt); err != nil {
		return RecoveryReceipt{}, err
	}

	if receipt.SchemaVersion != RecordSchemaVersion || receipt.CommitSHA != "" || receipt.Recorder != recorder || !commitSHA.MatchString(receipt.InspectedHead) ||
		len(receipt.EventIDs) == 0 || len(receipt.EventIDs) > MaxRecoveryEvents {
		return RecoveryReceipt{}, fmt.Errorf("%w: recovery receipt differs from recorder", ErrInvalidRecord)
	}

	for _, id := range receipt.EventIDs {
		if !operation.ValidIdentifier(id) {
			return RecoveryReceipt{}, fmt.Errorf("%w: invalid recovered event ID", ErrInvalidRecord)
		}
	}

	return receipt, nil
}
