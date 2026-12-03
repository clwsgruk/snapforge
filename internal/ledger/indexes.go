package ledger

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ScanBatchIndexRecord lists batch IDs without requiring a recursive tree read.
type ScanBatchIndexRecord struct {
	SchemaVersion string   `json:"schema_version"`
	ScanID        string   `json:"scan_id"`
	BatchIDs      []string `json:"batch_ids"`
}

func auditIndexPath(eventID string) string { return databranch.EventPath(eventID) }

// DecodeScanBatchIndex strictly decodes a batch discovery index.
func DecodeScanBatchIndex(data []byte) (ScanBatchIndexRecord, error) {
	var record ScanBatchIndexRecord
	if err := databranch.DecodeRecord(data, &record); err != nil {
		return ScanBatchIndexRecord{}, err
	}

	if record.SchemaVersion != databranch.RecordSchemaVersion || !recordComponent.MatchString(record.ScanID) {
		return ScanBatchIndexRecord{}, fmt.Errorf("%w: batch index schema or scan", databranch.ErrInvalidRecord)
	}

	for _, id := range record.BatchIDs {
		if !recordComponent.MatchString(id) {
			return ScanBatchIndexRecord{}, fmt.Errorf("%w: batch index id", databranch.ErrInvalidRecord)
		}
	}

	return record, nil
}

func putAuditRecords(changes map[string]Record, event operation.Envelope, record databranch.AuditRecord) error {
	return putRecord(changes, auditIndexPath(event.EventID), record)
}
