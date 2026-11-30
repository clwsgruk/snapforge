package ledger

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ScanBatchIndexRecord lists batch IDs without requiring a recursive tree read.
type ScanBatchIndexRecord struct {
	SchemaVersion string   `json:"schema_version"`
	ScanID        string   `json:"scan_id"`
	BatchIDs      []string `json:"batch_ids"`
}

func auditIndexPath(eventID string) string { return "audit/index/" + eventID + ".json" }

// DecodeScanBatchIndex strictly decodes a batch discovery index.
func DecodeScanBatchIndex(data []byte) (ScanBatchIndexRecord, error) {
	var record ScanBatchIndexRecord
	if err := decodeRecord(data, &record); err != nil {
		return ScanBatchIndexRecord{}, err
	}

	if record.SchemaVersion != RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) {
		return ScanBatchIndexRecord{}, fmt.Errorf("%w: batch index schema or scan", ErrInvalidRecord)
	}

	for _, id := range record.BatchIDs {
		if !recordComponent.MatchString(id) {
			return ScanBatchIndexRecord{}, fmt.Errorf("%w: batch index id", ErrInvalidRecord)
		}
	}

	return record, nil
}

func putAuditRecords(changes map[string]Record, event operation.Envelope, record AuditRecord) error {
	if err := putRecord(changes, auditPath(event), record); err != nil {
		return err
	}

	return putRecord(changes, auditIndexPath(event.EventID), record)
}
