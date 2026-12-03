package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	// RecordSchemaVersion identifies publisher-owned record JSON.
	RecordSchemaVersion = "snapforge-ledger-record-v1"
	// DashboardPath is the projection regenerated in every publisher commit.
	DashboardPath = "dashboard.json"
	// MaxRecordBytes bounds one decoded ledger record.
	MaxRecordBytes = 2 << 20
	// MaxRecentAudit bounds the dashboard's audit summary, not permanent records.
	MaxRecentAudit = 500
)

var (
	// ErrInvalidRecord reports malformed or unsafe data-branch JSON.
	ErrInvalidRecord = errors.New("invalid ledger record")
	// ErrEventConflict reports reuse of an event, scan or classification ID with
	// a different payload.
	ErrEventConflict = errors.New("ledger event identity conflicts with its recorded payload")
	// ErrBindingConflict reports a transition that changes its operation binding.
	ErrBindingConflict = errors.New("operation transition changes its immutable binding")

	recordComponent = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	recordDigest    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ArtifactCursorEntry records one handled artifact in the overlap window.
type ArtifactCursorEntry struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
}

// PublicationCursor is the durable artifact-created_at high-water mark.
// Acknowledged artifacts in the overlap window are skipped without download.
type PublicationCursor struct {
	SchemaVersion         string                `json:"schema_version"`
	ArtifactCreatedAt     time.Time             `json:"artifact_created_at"`
	CollectedAt           time.Time             `json:"collected_at"`
	AcknowledgedArtifacts []ArtifactCursorEntry `json:"acknowledged_artifacts,omitempty"`
}

// Equal reports whether two cursors would produce the same record.
func (c *PublicationCursor) Equal(other *PublicationCursor) bool {
	if c == nil || other == nil {
		return c == other
	}

	if c.SchemaVersion != other.SchemaVersion || !c.ArtifactCreatedAt.Equal(other.ArtifactCreatedAt) || !c.CollectedAt.Equal(other.CollectedAt) {
		return false
	}

	return slices.EqualFunc(c.AcknowledgedArtifacts, other.AcknowledgedArtifacts, func(left, right ArtifactCursorEntry) bool {
		return left.ID == right.ID && left.CreatedAt.Equal(right.CreatedAt)
	})
}

// EventReference acknowledges one accepted transition in an operation record.
type EventReference struct {
	EventID       string            `json:"event_id"`
	PayloadDigest string            `json:"payload_digest"`
	OccurredAt    time.Time         `json:"occurred_at"`
	Status        operation.Status  `json:"status"`
	Outcome       operation.Outcome `json:"outcome,omitempty"`
}

// OperationRecord is the durable operation projection and its transition index.
type OperationRecord struct {
	SchemaVersion    string               `json:"schema_version"`
	Operation        databranch.Operation `json:"operation"`
	Events           []EventReference     `json:"events"`
	TerminalEventID  string               `json:"terminal_event_id,omitempty"`
	TerminalRecovery *operation.Run       `json:"terminal_recovery,omitempty"`
	StagingOutcome   operation.Outcome    `json:"staging_outcome,omitempty"`
}

// AuditRecord is the immutable dedupe receipt and dashboard audit source for
// one event ID. Accepted is false when terminal-event protection or an older
// observation deliberately prevented a state transition.
type AuditRecord struct {
	SchemaVersion string                `json:"schema_version"`
	EventID       string                `json:"event_id"`
	PayloadDigest string                `json:"payload_digest"`
	Accepted      bool                  `json:"accepted"`
	Entry         databranch.AuditEntry `json:"entry"`
}

// ScanCoverageAttempt preserves one reconcile result. Expected inventory and
// batch assignments stay bound across attempts; returned and complete sets may
// grow as retained batch results arrive.
type ScanCoverageAttempt struct {
	EventID       string            `json:"event_id"`
	PayloadDigest string            `json:"payload_digest"`
	OperationID   string            `json:"operation_id"`
	Run           operation.Run     `json:"run"`
	Status        operation.Status  `json:"status"`
	Outcome       operation.Outcome `json:"outcome,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	OccurredAt    time.Time         `json:"occurred_at"`
	Scan          operation.Scan    `json:"scan"`
}

// ScanRecord binds a stable scan ID and inventory digest to all coverage attempts.
type ScanRecord struct {
	SchemaVersion   string                `json:"schema_version"`
	ScanID          string                `json:"scan_id"`
	InventoryDigest string                `json:"inventory_digest"`
	Attempts        []ScanCoverageAttempt `json:"attempts"`
}

// ScanBatchAttempt preserves one batch job's result at its run attempt.
type ScanBatchAttempt struct {
	EventID       string                    `json:"event_id"`
	PayloadDigest string                    `json:"payload_digest"`
	OperationID   string                    `json:"operation_id"`
	Run           operation.Run             `json:"run"`
	OccurredAt    time.Time                 `json:"occurred_at"`
	Result        operation.ScanBatchResult `json:"result"`
}

// ScanBatchRecord binds a batch's expected repositories across attempts.
type ScanBatchRecord struct {
	SchemaVersion   string             `json:"schema_version"`
	ScanID          string             `json:"scan_id"`
	BatchID         string             `json:"batch_id"`
	InventoryDigest string             `json:"inventory_digest"`
	Attempts        []ScanBatchAttempt `json:"attempts"`
}

// FindingRecord is the durable state of one stable repository finding.
type FindingRecord struct {
	SchemaVersion string              `json:"schema_version"`
	Finding       observation.Finding `json:"finding"`
}

// MeasurementRecord is one weekly branch measurement in stats/YYYY/MM/.
type MeasurementRecord struct {
	SchemaVersion string            `json:"schema_version"`
	EventID       string            `json:"event_id"`
	PayloadDigest string            `json:"payload_digest"`
	OperationID   string            `json:"operation_id"`
	MeasuredAt    time.Time         `json:"measured_at"`
	RecordedAt    time.Time         `json:"recorded_at"`
	Measure       operation.Measure `json:"measure"`
}

// EventDigest returns the canonical SHA-256 digest used for event dedupe and
// ambiguous-response lookup. Formatting differences in the retained artifact
// do not change the digest of a decoded envelope.
func EventDigest(event operation.Envelope) (string, error) {
	if event.IsRecovered() {
		// Separate sweeps can observe the same completed attempt. The first
		// receipt keeps its audit actor, while replay ignores recorder metadata.
		event.RecordedBy = nil
		event.Actor = ""
	}

	encoded, err := json.Marshal(event)
	if err != nil {
		return "", fmt.Errorf("encode operation event: %w", err)
	}

	sum := sha256.Sum256(encoded)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func auditPath(event operation.Envelope) string {
	return fmt.Sprintf("audit/%s/%s.json", event.OccurredAt.UTC().Format("2006/01"), event.EventID)
}

func statsPath(event operation.Envelope) string {
	return fmt.Sprintf("stats/%s/%s.json", event.OccurredAt.UTC().Format("2006/01"), event.EventID)
}

func operationPath(id string) string { return "operations/" + id + ".json" }
func scanPath(id string) string      { return "scans/" + id + ".json" }
func scanBatchKey(scanID, batchID string) string {
	return scanID + "/" + batchID
}

func scanBatchPath(scanID, batchID string) string {
	return "scans/" + scanID + "/batches/" + batchID + ".json"
}

func findingPath(id string) (string, error) {
	if !recordComponent.MatchString(id) {
		return "", fmt.Errorf("%w: finding id %q is not a safe record component", ErrInvalidRecord, id)
	}

	return "findings/" + id + ".json", nil
}

func encodeRecord(value any) ([]byte, error) {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode ledger record: %w", err)
	}

	return append(encoded, '\n'), nil
}

func decodeRecord(data []byte, target any) error {
	if len(data) == 0 || len(data) > MaxRecordBytes {
		return fmt.Errorf("%w: empty or over %d bytes", ErrInvalidRecord, MaxRecordBytes)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRecord, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing JSON value", ErrInvalidRecord)
	}

	return nil
}

// DecodePublicationCursor strictly decodes the durable collection high-water mark.
func DecodePublicationCursor(data []byte) (PublicationCursor, error) {
	var record PublicationCursor
	if err := decodeRecord(data, &record); err != nil {
		return PublicationCursor{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || record.ArtifactCreatedAt.IsZero() || record.CollectedAt.IsZero() {
		return PublicationCursor{}, fmt.Errorf("%w: publication cursor schema or timestamps", ErrInvalidRecord)
	}

	seen := make(map[int64]bool)
	for _, artifact := range record.AcknowledgedArtifacts {
		if artifact.ID <= 0 || artifact.CreatedAt.IsZero() || seen[artifact.ID] {
			return PublicationCursor{}, fmt.Errorf("%w: acknowledged artifact identity or timestamp", ErrInvalidRecord)
		}

		seen[artifact.ID] = true
	}

	return record, nil
}

// DecodeOperationRecord strictly decodes one operation transition record.
func DecodeOperationRecord(data []byte) (OperationRecord, error) {
	var record OperationRecord
	if err := decodeRecord(data, &record); err != nil {
		return OperationRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || record.Operation.ID == "" {
		return OperationRecord{}, fmt.Errorf("%w: operation schema or id", ErrInvalidRecord)
	}

	return record, nil
}

// DecodeAuditRecord strictly decodes one immutable event receipt.
func DecodeAuditRecord(data []byte) (AuditRecord, error) {
	var record AuditRecord
	if err := decodeRecord(data, &record); err != nil {
		return AuditRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !recordComponent.MatchString(record.EventID) ||
		!recordDigest.MatchString(record.PayloadDigest) || record.Entry.EventID != record.EventID {
		return AuditRecord{}, fmt.Errorf("%w: audit identity or digest", ErrInvalidRecord)
	}

	return record, nil
}

// DecodeScanRecord strictly decodes and validates all coverage attempts.
func DecodeScanRecord(data []byte) (ScanRecord, error) {
	var record ScanRecord
	if err := decodeRecord(data, &record); err != nil {
		return ScanRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) ||
		!recordDigest.MatchString(record.InventoryDigest) || len(record.Attempts) == 0 {
		return ScanRecord{}, fmt.Errorf("%w: scan identity, digest or attempts", ErrInvalidRecord)
	}

	for _, attempt := range record.Attempts {
		if attempt.OperationID == "" || attempt.Run.ID <= 0 {
			return ScanRecord{}, fmt.Errorf("%w: coverage operation or run", ErrInvalidRecord)
		}

		if attempt.Scan.ID != record.ScanID || attempt.Scan.Inventory.Digest != record.InventoryDigest {
			return ScanRecord{}, fmt.Errorf("%w: coverage attempt binding", ErrInvalidRecord)
		}

		if err := attempt.Scan.Validate(); err != nil {
			return ScanRecord{}, fmt.Errorf("%w: %w", ErrInvalidRecord, err)
		}
	}

	return record, nil
}

// DecodeScanBatchRecord strictly decodes and validates all batch attempts.
func DecodeScanBatchRecord(data []byte) (ScanBatchRecord, error) {
	var record ScanBatchRecord
	if err := decodeRecord(data, &record); err != nil {
		return ScanBatchRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) ||
		!recordComponent.MatchString(record.BatchID) || !recordDigest.MatchString(record.InventoryDigest) || len(record.Attempts) == 0 {
		return ScanBatchRecord{}, fmt.Errorf("%w: batch identity, digest or attempts", ErrInvalidRecord)
	}

	for _, attempt := range record.Attempts {
		if attempt.OperationID == "" || attempt.Run.ID <= 0 {
			return ScanBatchRecord{}, fmt.Errorf("%w: batch operation or run", ErrInvalidRecord)
		}

		if attempt.Result.ScanID != record.ScanID || attempt.Result.BatchID != record.BatchID || attempt.Result.InventoryDigest != record.InventoryDigest {
			return ScanBatchRecord{}, fmt.Errorf("%w: batch attempt binding", ErrInvalidRecord)
		}

		if err := attempt.Result.Validate(); err != nil {
			return ScanBatchRecord{}, fmt.Errorf("%w: %w", ErrInvalidRecord, err)
		}
	}

	return record, nil
}

func putRecord(changes map[string]Record, path string, value any) error {
	encoded, err := encodeRecord(value)
	if err != nil {
		return err
	}

	changes[path] = Record{Path: path, Content: encoded}

	return nil
}
