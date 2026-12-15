package databranch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// RecordSchemaVersion identifies durable publisher-owned records.
const RecordSchemaVersion = "snapforge-record-v2"

// MaxRecordBytes bounds the JSON for an individual publisher record.
const MaxRecordBytes = 2 << 20

// ErrInvalidRecord indicates malformed data or an inconsistent record binding.
var ErrInvalidRecord = errors.New("invalid data-branch record")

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
	SchemaVersion    string            `json:"schema_version"`
	Operation        Operation         `json:"operation"`
	Events           []EventReference  `json:"events"`
	TerminalEventID  string            `json:"terminal_event_id,omitempty"`
	TerminalRecovery *operation.Run    `json:"terminal_recovery,omitempty"`
	StagingOutcome   operation.Outcome `json:"staging_outcome,omitempty"`
}

// AuditRecord is the immutable dedupe receipt and dashboard audit source for
// one event ID. Accepted is false when terminal-event protection or an older
// observation deliberately prevented a state transition.
type AuditRecord struct {
	SchemaVersion string     `json:"schema_version"`
	EventID       string     `json:"event_id"`
	PayloadDigest string     `json:"payload_digest"`
	Accepted      bool       `json:"accepted"`
	Entry         AuditEntry `json:"entry"`
}

// MeasurementRecord is a pinned branch measurement from one maintenance attempt.
type MeasurementRecord struct {
	SchemaVersion string            `json:"schema_version"`
	EventID       string            `json:"event_id"`
	PayloadDigest string            `json:"payload_digest"`
	OperationID   string            `json:"operation_id"`
	MeasuredAt    time.Time         `json:"measured_at"`
	RecordedAt    time.Time         `json:"recorded_at"`
	Measure       operation.Measure `json:"measure"`
}

// EncodeRecord produces the canonical bytes used for publisher records.
func EncodeRecord(value any) ([]byte, error) {
	return encodeDocument(value, MaxRecordBytes, ErrInvalidRecord)
}

func encodeDocument(value any, limit int, tooLarge error) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode %T: %w", value, err)
	}

	data = append(data, '\n')
	if len(data) > limit {
		return nil, fmt.Errorf("%w: encoded %T exceeds %d bytes", tooLarge, value, limit)
	}

	return data, nil
}

// DecodeRecord strictly decodes one bounded publisher-owned JSON document.
func DecodeRecord(data []byte, target any) error {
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

// DecodeOperationRecord strictly decodes one operation transition record.
func DecodeOperationRecord(data []byte) (OperationRecord, error) {
	var record OperationRecord
	if err := DecodeRecord(data, &record); err != nil {
		return OperationRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !operation.ValidIdentifier(record.Operation.ID) {
		return OperationRecord{}, fmt.Errorf("%w: operation schema or id", ErrInvalidRecord)
	}

	return record, nil
}

// DecodeAuditRecord strictly decodes one immutable event receipt.
func DecodeAuditRecord(data []byte) (AuditRecord, error) {
	var record AuditRecord
	if err := DecodeRecord(data, &record); err != nil {
		return AuditRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !operation.ValidIdentifier(record.EventID) ||
		!operation.ValidPayloadDigest(record.PayloadDigest) || record.Entry.EventID != record.EventID {
		return AuditRecord{}, fmt.Errorf("%w: audit identity or digest", ErrInvalidRecord)
	}

	return record, nil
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
