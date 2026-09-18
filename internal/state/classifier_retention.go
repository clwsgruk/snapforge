package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

// ExpireClassifierInputs drops expanded analytics inputs after the retention
// deadline. Counts, coordinates, decisions and redacted matching excerpts remain.
// Legacy operational documents have their own lifecycle and are not deleted here.
func (s *Store) ExpireClassifierInputs(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE classifier_evaluations SET input='null', input_expired=1
		WHERE recorded_at<? AND input_expired=0`, before.UTC().Format(classifierstats.TimestampFormat))
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}

// RedactClassificationDocuments expires duplicate expanded inputs in a bounded
// batch of old assessment/observation documents. Immutable decision metadata and
// references survive; the document explicitly records input expiry.
func (s *Store) RedactClassificationDocuments(ctx context.Context, before time.Time) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, payload FROM documents
		WHERE kind IN ('classification-evidence','repository_observation') AND created_at<?
		AND COALESCE(json_extract(payload,'$.analytics_input_expired'),0)=0
		ORDER BY id LIMIT 100`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}

	type expired struct {
		id      int64
		payload []byte
	}

	batch := []expired{}

	for rows.Next() {
		var item expired

		scanErr := rows.Scan(&item.id, &item.payload)
		if scanErr != nil {
			_ = rows.Close() // Preserve the primary scan error.

			return 0, scanErr
		}

		batch = append(batch, item)
	}

	errErr := rows.Err()
	if errErr != nil {
		_ = rows.Close() // Preserve the primary iteration error.

		return 0, errErr
	}

	closeErr := rows.Close()
	if closeErr != nil {
		return 0, closeErr
	}

	for _, item := range batch {
		clean, _, err := classifierstats.RedactJSON(item.payload)
		if err != nil {
			return 0, err
		}

		var value map[string]any

		unmarshalErr := json.Unmarshal(clean, &value)
		if unmarshalErr != nil {
			return 0, unmarshalErr
		}

		expireExpandedInput(value)
		value["analytics_input_expired"] = true

		payload, err := json.Marshal(value)
		if err != nil {
			return 0, err
		}

		_, execContextErr := s.db.ExecContext(ctx, `UPDATE documents SET payload=? WHERE id=?`, string(payload), item.id)
		if execContextErr != nil {
			return 0, execContextErr
		}
	}

	return len(batch), nil
}

func expireExpandedInput(value any) {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			switch key {
			case "lines", "annotations", "failed_log_excerpt", "failed_job_logs":
				delete(v, key)
			default:
				expireExpandedInput(child)
			}
		}
	case []any:
		for _, child := range v {
			expireExpandedInput(child)
		}
	}
}
