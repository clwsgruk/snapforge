package ledger

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	// MaxRecentAudit bounds the dashboard's audit summary, not permanent records.
	MaxRecentAudit = 500
)

var (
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

func auditPath(event operation.Envelope) string {
	return fmt.Sprintf("audit/%s/%s.json", event.OccurredAt.UTC().Format("2006/01"), event.EventID)
}

func scanPath(id string) string                  { return "scans/" + id + ".json" }
func scanBatchKey(scanID, batchID string) string { return scanID + "/" + batchID }

func scanBatchPath(scanID, batchID string) string {
	return "scans/" + scanID + "/batches/" + batchID + ".json"
}

func findingPath(id string) (string, error) {
	if !recordComponent.MatchString(id) {
		return "", fmt.Errorf("%w: finding id %q is not a safe record component", databranch.ErrInvalidRecord, id)
	}

	return "findings/" + id + ".json", nil
}

// DecodePublicationCursor strictly decodes the durable collection high-water mark.
func DecodePublicationCursor(data []byte) (PublicationCursor, error) {
	var record PublicationCursor
	if err := databranch.DecodeRecord(data, &record); err != nil {
		return PublicationCursor{}, err
	}

	if record.SchemaVersion != databranch.RecordSchemaVersion || record.ArtifactCreatedAt.IsZero() || record.CollectedAt.IsZero() {
		return PublicationCursor{}, fmt.Errorf("%w: publication cursor schema or timestamps", databranch.ErrInvalidRecord)
	}

	seen := make(map[int64]bool)
	for _, artifact := range record.AcknowledgedArtifacts {
		if artifact.ID <= 0 || artifact.CreatedAt.IsZero() || seen[artifact.ID] {
			return PublicationCursor{}, fmt.Errorf("%w: acknowledged artifact identity or timestamp", databranch.ErrInvalidRecord)
		}

		seen[artifact.ID] = true
	}

	return record, nil
}

// DecodeScanRecord strictly decodes and validates all coverage attempts.
func DecodeScanRecord(data []byte) (ScanRecord, error) {
	var record ScanRecord
	if err := databranch.DecodeRecord(data, &record); err != nil {
		return ScanRecord{}, err
	}

	if record.SchemaVersion != databranch.RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) ||
		!recordDigest.MatchString(record.InventoryDigest) || len(record.Attempts) == 0 {
		return ScanRecord{}, fmt.Errorf("%w: scan identity, digest or attempts", databranch.ErrInvalidRecord)
	}

	for _, attempt := range record.Attempts {
		if attempt.OperationID == "" || attempt.Run.ID <= 0 {
			return ScanRecord{}, fmt.Errorf("%w: coverage operation or run", databranch.ErrInvalidRecord)
		}

		if attempt.Scan.ID != record.ScanID || attempt.Scan.Inventory.Digest != record.InventoryDigest {
			return ScanRecord{}, fmt.Errorf("%w: coverage attempt binding", databranch.ErrInvalidRecord)
		}

		if err := attempt.Scan.Validate(); err != nil {
			return ScanRecord{}, fmt.Errorf("%w: %w", databranch.ErrInvalidRecord, err)
		}
	}

	return record, nil
}

// DecodeScanBatchRecord strictly decodes and validates all batch attempts.
func DecodeScanBatchRecord(data []byte) (ScanBatchRecord, error) {
	var record ScanBatchRecord
	if err := databranch.DecodeRecord(data, &record); err != nil {
		return ScanBatchRecord{}, err
	}

	if record.SchemaVersion != databranch.RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) ||
		!recordComponent.MatchString(record.BatchID) || !recordDigest.MatchString(record.InventoryDigest) || len(record.Attempts) == 0 {
		return ScanBatchRecord{}, fmt.Errorf("%w: batch identity, digest or attempts", databranch.ErrInvalidRecord)
	}

	for _, attempt := range record.Attempts {
		if attempt.OperationID == "" || attempt.Run.ID <= 0 {
			return ScanBatchRecord{}, fmt.Errorf("%w: batch operation or run", databranch.ErrInvalidRecord)
		}

		if attempt.Result.ScanID != record.ScanID || attempt.Result.BatchID != record.BatchID || attempt.Result.InventoryDigest != record.InventoryDigest {
			return ScanBatchRecord{}, fmt.Errorf("%w: batch attempt binding", databranch.ErrInvalidRecord)
		}

		if err := attempt.Result.Validate(); err != nil {
			return ScanBatchRecord{}, fmt.Errorf("%w: %w", databranch.ErrInvalidRecord, err)
		}
	}

	return record, nil
}

func putRecord(changes map[string]Record, path string, value any) error {
	encoded, err := databranch.EncodeRecord(value)
	if err != nil {
		return err
	}

	changes[path] = Record{Path: path, Content: encoded}

	return nil
}
