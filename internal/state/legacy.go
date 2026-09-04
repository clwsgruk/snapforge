package state

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const legacyMigrationVersion = 2

func (s *Store) migrateLegacy(ctx context.Context) error {
	var applied int
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=?)`, legacyMigrationVersion).Scan(&applied); err != nil {
		return fmt.Errorf("check legacy migration: %w", err)
	}
	if applied != 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin legacy migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.
	references := map[string]int64{}
	patterns := []struct {
		kind, pattern string
	}{
		{kind: "snapshot", pattern: "snapshots/*.json"},
		{kind: "observation", pattern: "observations/*.json"},
		{kind: "classification", pattern: "classifications/*.json"},
		{kind: "action_plan", pattern: "actions/action-plan-*.json"},
	}
	for _, item := range patterns {
		paths, err := filepath.Glob(filepath.Join(s.root, item.pattern))
		if err != nil {
			return fmt.Errorf("list legacy %s documents: %w", item.kind, err)
		}
		sort.Strings(paths)
		for _, path := range paths {
			id, err := importLegacyDocument(ctx, tx, legacyDocument{Kind: item.kind, Key: filepath.Base(path), Path: path})
			if err != nil {
				return err
			}
			references[path] = id
		}
	}
	for _, item := range []struct{ kind, name, key string }{
		{kind: "inventory", name: "inventory.json", key: "current"},
		{kind: "runtime_state", name: "state.json", key: "current"},
	} {
		path := filepath.Join(s.root, item.name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("inspect legacy %s: %w", item.name, err)
		}
		if _, err := importLegacyDocument(ctx, tx, legacyDocument{Kind: item.kind, Key: item.key, Path: path}); err != nil {
			return err
		}
	}
	if err := importLegacyCaches(ctx, tx, s.root, references); err != nil {
		return err
	}
	if err := importLegacyAudit(ctx, tx, s.root); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, legacyMigrationVersion, now()); err != nil {
		return fmt.Errorf("record legacy migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit legacy migration: %w", err)
	}
	return nil
}

type legacyDocument struct {
	Kind string
	Key  string
	Path string
}

func importLegacyDocument(ctx context.Context, tx *sql.Tx, document legacyDocument) (int64, error) {
	payload, err := os.ReadFile(document.Path)
	if err != nil {
		return 0, fmt.Errorf("read legacy state %s: %w", document.Path, err)
	}
	if !json.Valid(payload) {
		return 0, fmt.Errorf("read legacy state %s: invalid JSON", document.Path)
	}
	timestamp := now()
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO documents(kind, document_key, created_at, updated_at, payload) VALUES(?, ?, ?, ?, ?) RETURNING id`,
		document.Kind, document.Key, timestamp, timestamp, string(payload)).Scan(&id); err != nil {
		return 0, fmt.Errorf("import legacy state %s: %w", document.Path, err)
	}
	return id, nil
}

func importLegacyCaches(ctx context.Context, tx *sql.Tx, root string, references map[string]int64) error {
	type cacheItem struct {
		path      string
		namespace string
		bucket    string
		field     string
	}
	items := []cacheItem{
		{path: filepath.Join(root, "classification-cache.json"), namespace: "classification", bucket: "findings", field: "classification_path"},
		{path: filepath.Join(root, "cache.json"), namespace: "action_plan", bucket: "action_plans"},
	}
	for _, item := range items {
		payload, err := os.ReadFile(item.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read legacy cache %s: %w", item.path, err)
		}
		var wrapper map[string]any
		if err := json.Unmarshal(payload, &wrapper); err != nil {
			return fmt.Errorf("decode legacy cache %s: %w", item.path, err)
		}
		bucket, _ := wrapper[item.bucket].(map[string]any)
		for key, raw := range bucket {
			path, _ := raw.(string)
			if mapping, ok := raw.(map[string]any); ok {
				path, _ = mapping[item.field].(string)
			}
			id := references[path]
			if id == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO cache_entries(namespace, cache_key, document_id, updated_at) VALUES(?, ?, ?, ?)`, item.namespace, key, id, now()); err != nil {
				return fmt.Errorf("import legacy cache %s: %w", item.path, err)
			}
		}
	}
	return nil
}

func importLegacyAudit(ctx context.Context, tx *sql.Tx, root string) error {
	ledgerPath := filepath.Join(root, "actions.jsonl")
	ledger, err := os.Open(ledgerPath)
	if err == nil {
		defer func() { _ = ledger.Close() }() // The migration owns only this read handle.
		scanner := bufio.NewScanner(ledger)
		for scanner.Scan() {
			var record map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
				return fmt.Errorf("decode legacy audit %s: %w", ledgerPath, err)
			}
			if err := insertAudit(ctx, tx, record); err != nil {
				return err
			}
		}
		return scanner.Err()
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read legacy audit %s: %w", ledgerPath, err)
	}
	paths, err := filepath.Glob(filepath.Join(root, "actions", "action-*.json"))
	if err != nil {
		return fmt.Errorf("list legacy action records: %w", err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if strings.HasPrefix(filepath.Base(path), "action-plan-") {
			continue
		}
		payload, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read legacy action %s: %w", path, err)
		}
		var record map[string]any
		if err := json.Unmarshal(payload, &record); err != nil {
			return fmt.Errorf("decode legacy action %s: %w", path, err)
		}
		if err := insertAudit(ctx, tx, record); err != nil {
			return err
		}
	}
	return nil
}

func insertAudit(ctx context.Context, tx *sql.Tx, record map[string]any) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode legacy audit metadata: %w", err)
	}
	entry := auditFields(record)
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_log(recorded_at, repository, action, mode, status, dedupe_key, url,
		issue_number, pr_number, error_code, reason, metadata, cycle_id) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.RecordedAt, entry.Repository, entry.Action, entry.Mode, entry.Status, entry.DedupeKey, entry.URL,
		entry.IssueNumber, entry.PRNumber, entry.ErrorCode, entry.Reason, string(payload), nullableCycleID(entry.CycleID))
	return err
}
