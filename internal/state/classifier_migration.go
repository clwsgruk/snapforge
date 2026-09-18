package state

import (
	"context"
	"encoding/json"
)

// ClassificationDocument is an immutable migration source, ordered by commit ID.
type ClassificationDocument struct {
	ID                   int64
	Reference, CreatedAt string
	Payload              json.RawMessage
}

// ClassificationDocuments returns a bounded migration batch after a durable cursor.
func (s *Store) ClassificationDocuments(ctx context.Context, after int64, limit int) ([]ClassificationDocument, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,created_at,payload FROM documents WHERE kind='classification-evidence' AND id>? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []ClassificationDocument{}

	for rows.Next() {
		var d ClassificationDocument

		scanErr := rows.Scan(&d.ID, &d.CreatedAt, &jsonScanner{&d.Payload})
		if scanErr != nil {
			return nil, scanErr
		}

		d.Reference = documentReference(d.ID)
		result = append(result, d)
	}

	return result, rows.Err()
}

// ClassificationObservations finds candidate immutable observations by job ID.
// The caller must verify the original classification digest before binding it.
// A bounded result avoids an unbounded scan through repeated hourly snapshots.
func (s *Store) ClassificationObservations(ctx context.Context, jobID string) ([]ClassificationDocument, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,d.created_at,d.payload FROM documents d WHERE d.kind='repository_observation'
 AND EXISTS (
	 SELECT 1 FROM json_each(d.payload,'$.failed_runs') r,
	 json_each(r.value,'$.details.job_evidence') j
	 WHERE CAST(json_extract(j.value,'$.id') AS TEXT)=?
 ) ORDER BY d.id LIMIT 200`, jobID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // Read failures are reported by Scan or Rows.Err.

	result := []ClassificationDocument{}

	for rows.Next() {
		var d ClassificationDocument

		scanErr := rows.Scan(&d.ID, &d.CreatedAt, &jsonScanner{&d.Payload})
		if scanErr != nil {
			return nil, scanErr
		}

		d.Reference = documentReference(d.ID)
		result = append(result, d)
	}

	return result, rows.Err()
}
