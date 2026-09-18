package state

import (
	"context"
	"encoding/json"
	"fmt"
)

// SaveConfiguration persists the complete effective process configuration.
func (s *Store) SaveConfiguration(ctx context.Context, values map[string]any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin configuration update: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.

	for key, value := range values {
		payload, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode configuration %s: %w", key, err)
		}

		_, execContextErr := tx.ExecContext(ctx, `INSERT INTO configuration(key, value, updated_at) VALUES(?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, string(payload), now())
		if execContextErr != nil {
			return fmt.Errorf("save configuration %s: %w", key, execContextErr)
		}
	}

	return tx.Commit()
}

// Configuration returns all persisted configuration values.
func (s *Store) Configuration(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM configuration ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	defer func() { _ = rows.Close() }() // The returned values are already copied from the rows.

	result := map[string]json.RawMessage{}

	for rows.Next() {
		var (
			key   string
			value []byte
		)

		scanErr := rows.Scan(&key, &value)
		if scanErr != nil {
			return nil, fmt.Errorf("scan configuration: %w", scanErr)
		}

		result[key] = append(json.RawMessage(nil), value...)
	}

	return result, rows.Err()
}

// ConfigurationOverrides returns the operator override revision and values.
func (s *Store) ConfigurationOverrides(ctx context.Context) (int64, map[string]json.RawMessage, error) {
	var revision int64

	scanErr := s.db.QueryRowContext(ctx, `SELECT revision FROM configuration_override_revision WHERE id=1`).Scan(&revision)
	if scanErr != nil {
		return 0, nil, fmt.Errorf("read configuration override revision: %w", scanErr)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM configuration_overrides ORDER BY key`)
	if err != nil {
		return 0, nil, fmt.Errorf("read configuration overrides: %w", err)
	}

	defer func() { _ = rows.Close() }() // Values are copied; scan and iteration errors are returned separately.

	values := map[string]json.RawMessage{}

	for rows.Next() {
		var (
			key   string
			value []byte
		)

		if err := rows.Scan(&key, &value); err != nil {
			return 0, nil, fmt.Errorf("scan configuration override: %w", err)
		}

		values[key] = append(json.RawMessage(nil), value...)
	}

	return revision, values, rows.Err()
}

// UpdateConfigurationOverrides atomically applies changes at an expected revision.
// A JSON null value clears an override and restores its deployment baseline.
func (s *Store) UpdateConfigurationOverrides(ctx context.Context, expected int64, changes map[string]json.RawMessage) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin configuration override update: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.

	result, err := tx.ExecContext(ctx, `UPDATE configuration_override_revision SET revision=revision+1 WHERE id=1 AND revision=?`, expected)
	if err != nil {
		return 0, fmt.Errorf("advance configuration override revision: %w", err)
	}

	updated, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count configuration override revision update: %w", err)
	}

	if updated != 1 {
		return 0, ErrConflict
	}

	for key, value := range changes {
		if string(value) == "null" {
			_, execContextErr := tx.ExecContext(ctx, `DELETE FROM configuration_overrides WHERE key=?`, key)
			if execContextErr != nil {
				return 0, fmt.Errorf("clear configuration override %s: %w", key, execContextErr)
			}

			continue
		}

		_, saveErr := tx.ExecContext(ctx, `INSERT INTO configuration_overrides(key, value, updated_at) VALUES(?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, string(value), now())
		if saveErr != nil {
			return 0, fmt.Errorf("save configuration override %s: %w", key, saveErr)
		}
	}

	commitErr := tx.Commit()
	if commitErr != nil {
		return 0, fmt.Errorf("commit configuration override update: %w", commitErr)
	}

	return expected + 1, nil
}
