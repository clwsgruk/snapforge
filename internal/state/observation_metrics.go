package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var errInvalidObservationMetrics = errors.New("invalid observation metrics document")

// ObservationMetrics is authoritative coverage of the unique current inventory.
// Partial is a subset of Observed, and Monitored equals Observed plus Missing.
// Zero timestamps mean that the corresponding inventory or observations are absent.
type ObservationMetrics struct {
	InventoryAvailable   bool
	Monitored            int
	Observed             int
	Missing              int
	Partial              int
	InventoryCollectedAt time.Time
	OldestCollectedAt    time.Time
	NewestCollectedAt    time.Time
}

// ObservationMetrics reads inventory and relevant cache entries in one transaction.
// It imposes no population cap and ignores payloads of decommissioned repositories.
// A missing inventory succeeds with zero coverage; selected corrupt evidence fails
// the entire sample. Cancellation is cooperative, including database-driver work.
func (s *Store) ObservationMetrics(ctx context.Context) (ObservationMetrics, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ObservationMetrics{}, fmt.Errorf("begin observation metrics read: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback releases the read transaction on failure; harmless after commit.

	result, err := readObservationMetrics(ctx, tx)
	if err != nil {
		return ObservationMetrics{}, err
	}

	if err = ctx.Err(); err != nil {
		return ObservationMetrics{}, err
	}

	if err = tx.Commit(); err != nil {
		return ObservationMetrics{}, fmt.Errorf("complete observation metrics read: %w", err)
	}

	if err = ctx.Err(); err != nil {
		return ObservationMetrics{}, err
	}

	return result, nil
}

func readObservationMetrics(ctx context.Context, tx *sql.Tx) (ObservationMetrics, error) {
	var payload string

	err := tx.QueryRowContext(ctx, `SELECT payload FROM documents WHERE kind='repository_inventory' ORDER BY created_at DESC,id DESC LIMIT 1`).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return ObservationMetrics{}, nil
	}

	if err != nil {
		return ObservationMetrics{}, fmt.Errorf("read observation metrics inventory: %w", err)
	}

	result, raw, err := projectObservationMetricsInventory(ctx, payload)
	if err != nil {
		return ObservationMetrics{}, err
	}

	// json_each avoids SQLite parameter limits and keeps population selection uncapped.
	rows, err := tx.QueryContext(ctx, `WITH monitored AS (SELECT DISTINCT value AS name FROM json_each(?))
 SELECT m.name,c.document_id,d.kind,d.payload FROM monitored m
 LEFT JOIN cache_entries c ON c.namespace='repository-observation' AND c.cache_key=m.name
 LEFT JOIN documents d ON d.id=c.document_id`, string(raw))
	if err != nil {
		return ObservationMetrics{}, fmt.Errorf("read observation metrics cache: %w", err)
	}
	defer func() { _ = rows.Close() }() // Rows are fully consumed before returning or the read transaction is rolled back.

	for rows.Next() {
		if err = ctx.Err(); err != nil {
			return ObservationMetrics{}, err
		}

		var (
			name                     string
			documentID               sql.NullInt64
			kind, observationPayload sql.NullString
		)
		if err = rows.Scan(&name, &documentID, &kind, &observationPayload); err != nil {
			return ObservationMetrics{}, fmt.Errorf("scan observation metrics cache: %w", err)
		}

		if !documentID.Valid {
			result.Missing++

			continue
		}

		if !kind.Valid || kind.String != "repository_observation" || !observationPayload.Valid {
			return ObservationMetrics{}, fmt.Errorf("%w: %s cache does not reference a repository observation", errInvalidObservationMetrics, name)
		}

		var observation struct {
			CollectedAt     string            `json:"collected_at"`
			CollectorErrors []json.RawMessage `json:"collector_errors"`
		}
		if err = json.Unmarshal([]byte(observationPayload.String), &observation); err != nil {
			return ObservationMetrics{}, fmt.Errorf("decode %s observation metrics: %w", name, err)
		}

		observedAt, err := observationMetricsTime(observation.CollectedAt)
		if err != nil {
			return ObservationMetrics{}, fmt.Errorf("%s observation collected_at: %w", name, err)
		}

		result.Observed++
		if len(observation.CollectorErrors) > 0 {
			result.Partial++
		}

		if result.OldestCollectedAt.IsZero() || observedAt.Before(result.OldestCollectedAt) {
			result.OldestCollectedAt = observedAt
		}

		if result.NewestCollectedAt.IsZero() || observedAt.After(result.NewestCollectedAt) {
			result.NewestCollectedAt = observedAt
		}
	}

	if err = rows.Err(); err != nil {
		return ObservationMetrics{}, fmt.Errorf("iterate observation metrics cache: %w", err)
	}

	if err = rows.Close(); err != nil {
		return ObservationMetrics{}, fmt.Errorf("close observation metrics cache: %w", err)
	}

	return result, nil
}

func observationMetricsTime(value string) (time.Time, error) {
	timestamp, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %w", errInvalidObservationMetrics, err)
	}

	if timestamp.IsZero() {
		return time.Time{}, fmt.Errorf("%w: zero collected_at", errInvalidObservationMetrics)
	}

	return timestamp, nil
}

// projectObservationMetricsInventory validates only the coverage-relevant fields.
func projectObservationMetricsInventory(ctx context.Context, payload string) (ObservationMetrics, json.RawMessage, error) {
	var (
		err       error
		inventory struct {
			CollectedAt  string          `json:"collected_at"`
			Repositories json.RawMessage `json:"repositories"`
		}
	)
	if err = json.Unmarshal([]byte(payload), &inventory); err != nil {
		return ObservationMetrics{}, nil, fmt.Errorf("decode observation metrics inventory: %w", err)
	}

	collectedAt, err := observationMetricsTime(inventory.CollectedAt)
	if err != nil {
		return ObservationMetrics{}, nil, fmt.Errorf("inventory collected_at: %w", err)
	}

	raw := bytes.TrimSpace(inventory.Repositories)
	if len(raw) == 0 || raw[0] != '[' {
		return ObservationMetrics{}, nil, fmt.Errorf("%w: inventory repositories must be an array", errInvalidObservationMetrics)
	}

	var repositories []string
	if err = json.Unmarshal(raw, &repositories); err != nil {
		return ObservationMetrics{}, nil, fmt.Errorf("decode observation metrics repository names: %w", err)
	}

	unique := make(map[string]bool, len(repositories))
	for _, name := range repositories {
		if err = ctx.Err(); err != nil {
			return ObservationMetrics{}, nil, err
		}

		if name == "" {
			return ObservationMetrics{}, nil, fmt.Errorf("%w: empty inventory repository name", errInvalidObservationMetrics)
		}

		unique[name] = true
	}

	result := ObservationMetrics{
		InventoryAvailable:   true,
		Monitored:            len(unique),
		InventoryCollectedAt: collectedAt,
	}

	return result, raw, nil
}
