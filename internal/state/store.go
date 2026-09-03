// Package state persists monitor state in an embedded SQLite database.
package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	// Register the CGo-free SQLite database/sql driver used by Store.
	_ "modernc.org/sqlite"
)

const databaseName = "monitor.db"

// ErrNoDocument reports that a requested state document does not exist.
var ErrNoDocument = errors.New("state document not found")

// AuditEntry is one append-only record of an attempted monitor action.
type AuditEntry struct {
	ID          int64           `json:"id"`
	CycleID     int64           `json:"cycle_id,omitempty"`
	RecordedAt  string          `json:"recorded_at"`
	Repository  string          `json:"repo"`
	Action      string          `json:"action"`
	Mode        string          `json:"mode"`
	Status      string          `json:"status"`
	DedupeKey   string          `json:"dedupe_key,omitempty"`
	URL         string          `json:"url,omitempty"`
	IssueNumber string          `json:"issue_number,omitempty"`
	PRNumber    string          `json:"pr_number,omitempty"`
	ErrorCode   string          `json:"error_code,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Metadata    json.RawMessage `json:"metadata"`
}

// Store manages monitor state in one database rooted at an explicit directory.
type Store struct {
	root string
	db   *sql.DB
}

// New opens or creates the state database rooted at root and applies migrations.
func New(root string) (*Store, error) {
	if root == "" || root == "." {
		return nil, errors.New("state directory must be explicit")
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	path := filepath.Join(root, databaseName)
	dsn := "file:" + url.PathEscape(path) + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	store := &Store{root: root, db: db}
	if err := store.migrate(context.Background()); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := os.Chmod(path, 0o640); err != nil {
		return nil, errors.Join(fmt.Errorf("set state database permissions: %w", err), db.Close())
	}
	if err := store.migrateLegacy(context.Background()); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := store.migrateSnapshotCycles(context.Background()); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return store, nil
}

// Close releases database resources.
func (s *Store) Close() error { return s.db.Close() }

// Root returns the store's root directory.
func (s *Store) Root() string { return s.root }

// Path returns the SQLite database path.
func (s *Store) Path() string { return filepath.Join(s.root, databaseName) }

func (s *Store) migrate(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS documents (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			document_key TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			payload TEXT NOT NULL CHECK(json_valid(payload)),
			UNIQUE(kind, document_key)
		)`,
		`CREATE INDEX IF NOT EXISTS documents_kind_created ON documents(kind, created_at DESC, id DESC)`,
		`CREATE TABLE IF NOT EXISTS configuration (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL CHECK(json_valid(value)),
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS cache_entries (
			namespace TEXT NOT NULL,
			cache_key TEXT NOT NULL,
			document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(namespace, cache_key)
		)`,
		`CREATE TABLE IF NOT EXISTS monitor_cycles (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			started_at TEXT NOT NULL,
			collected_at TEXT NOT NULL DEFAULT '',
			completed_at TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK(status IN ('running', 'succeeded', 'failed')),
			error TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS monitor_cycles_status_id ON monitor_cycles(status, id DESC)`,
		`CREATE TABLE IF NOT EXISTS cycle_documents (
			cycle_id INTEGER NOT NULL REFERENCES monitor_cycles(id) ON DELETE CASCADE,
			role TEXT NOT NULL CHECK(role IN ('observation', 'classification')),
			ordinal INTEGER NOT NULL,
			document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE RESTRICT,
			PRIMARY KEY(cycle_id, role, ordinal)
		)`,
		`CREATE TABLE IF NOT EXISTS audit_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			recorded_at TEXT NOT NULL,
			repository TEXT NOT NULL,
			action TEXT NOT NULL,
			mode TEXT NOT NULL,
			status TEXT NOT NULL,
			dedupe_key TEXT NOT NULL DEFAULT '',
			url TEXT NOT NULL DEFAULT '',
			issue_number TEXT NOT NULL DEFAULT '',
			pr_number TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			metadata TEXT NOT NULL CHECK(json_valid(metadata)),
			cycle_id INTEGER REFERENCES monitor_cycles(id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS audit_repo_time ON audit_log(repository, recorded_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS audit_dedupe_status ON audit_log(dedupe_key, status)`,
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin database migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply database migration: %w", err)
		}
	}
	var cycleColumn int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('audit_log') WHERE name='cycle_id')`).Scan(&cycleColumn); err != nil {
		return fmt.Errorf("inspect audit cycle column: %w", err)
	}
	if cycleColumn == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE audit_log ADD COLUMN cycle_id INTEGER REFERENCES monitor_cycles(id) ON DELETE SET NULL`); err != nil {
			return fmt.Errorf("add audit cycle column: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES(1, ?)`, now()); err != nil {
		return fmt.Errorf("record database migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit database migration: %w", err)
	}
	return nil
}

// SaveDocument upserts a JSON document and returns its stable database reference.
func (s *Store) SaveDocument(ctx context.Context, kind, key string, value any) (string, error) {
	if strings.TrimSpace(kind) == "" || strings.TrimSpace(key) == "" {
		return "", errors.New("document kind and key are required")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %s document: %w", kind, err)
	}
	timestamp := now()
	var id int64
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO documents(kind, document_key, created_at, updated_at, payload)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(kind, document_key) DO UPDATE SET updated_at=excluded.updated_at, payload=excluded.payload
		RETURNING id`, kind, key, timestamp, timestamp, string(payload)).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("save %s document: %w", kind, err)
	}
	return documentReference(id), nil
}

// CreateDocument inserts an immutable JSON document and returns its database reference.
func (s *Store) CreateDocument(ctx context.Context, kind, key string, value any) (string, error) {
	if strings.TrimSpace(kind) == "" || strings.TrimSpace(key) == "" {
		return "", errors.New("document kind and key are required")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %s document: %w", kind, err)
	}
	timestamp := now()
	var id int64
	err = s.db.QueryRowContext(ctx, `INSERT INTO documents(kind, document_key, created_at, updated_at, payload)
		VALUES(?, ? || ':' || lower(hex(randomblob(16))), ?, ?, ?) RETURNING id`, kind, key, timestamp, timestamp, string(payload)).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("create %s document: %w", kind, err)
	}
	return documentReference(id), nil
}

// ReadDocument decodes a document reference into target.
func (s *Store) ReadDocument(ctx context.Context, reference string, target any) error {
	if !strings.HasPrefix(reference, "db://") {
		data, err := os.ReadFile(reference)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, target); err != nil {
			return err
		}
		return nil
	}
	id, err := parseDocumentReference(reference)
	if err != nil {
		return err
	}
	var payload string
	if err := s.db.QueryRowContext(ctx, `SELECT payload FROM documents WHERE id=?`, id).Scan(&payload); errors.Is(err, sql.ErrNoRows) {
		return ErrNoDocument
	} else if err != nil {
		return fmt.Errorf("read document: %w", err)
	}
	if err := json.Unmarshal([]byte(payload), target); err != nil {
		return fmt.Errorf("decode document: %w", err)
	}
	return nil
}

// LatestDocument decodes the newest document of kind into target and returns its reference.
func (s *Store) LatestDocument(ctx context.Context, kind string, target any) (string, error) {
	var id int64
	var payload string
	err := s.db.QueryRowContext(ctx, `SELECT id, payload FROM documents WHERE kind=? ORDER BY created_at DESC, id DESC LIMIT 1`, kind).Scan(&id, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoDocument
	}
	if err != nil {
		return "", fmt.Errorf("read latest %s document: %w", kind, err)
	}
	if err := json.Unmarshal([]byte(payload), target); err != nil {
		return "", fmt.Errorf("decode latest %s document: %w", kind, err)
	}
	return documentReference(id), nil
}

// CacheDocument associates a cache key with a stored document.
func (s *Store) CacheDocument(ctx context.Context, namespace, key, reference string) error {
	id, err := parseDocumentReference(reference)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO cache_entries(namespace, cache_key, document_id, updated_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(namespace, cache_key) DO UPDATE SET document_id=excluded.document_id, updated_at=excluded.updated_at`, namespace, key, id, now())
	if err != nil {
		return fmt.Errorf("save %s cache entry: %w", namespace, err)
	}
	return nil
}

// CachedDocument returns the document reference associated with a cache key.
func (s *Store) CachedDocument(ctx context.Context, namespace, key string) (string, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT document_id FROM cache_entries WHERE namespace=? AND cache_key=?`, namespace, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoDocument
	}
	if err != nil {
		return "", fmt.Errorf("read %s cache entry: %w", namespace, err)
	}
	return documentReference(id), nil
}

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
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration(key, value, updated_at) VALUES(?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, string(payload), now()); err != nil {
			return fmt.Errorf("save configuration %s: %w", key, err)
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
		var key string
		var value []byte
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("scan configuration: %w", err)
		}
		result[key] = append(json.RawMessage(nil), value...)
	}
	return result, rows.Err()
}

// AppendAudit appends a structured action record to the audit log.
func (s *Store) AppendAudit(ctx context.Context, record map[string]any) (int64, error) {
	payload, err := json.Marshal(record)
	if err != nil {
		return 0, fmt.Errorf("encode audit metadata: %w", err)
	}
	entry := auditFields(record)
	result, err := s.db.ExecContext(ctx, `INSERT INTO audit_log(
		recorded_at, repository, action, mode, status, dedupe_key, url, issue_number, pr_number, error_code, reason, metadata, cycle_id
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, entry.RecordedAt, entry.Repository, entry.Action, entry.Mode, entry.Status,
		entry.DedupeKey, entry.URL, entry.IssueNumber, entry.PRNumber, entry.ErrorCode, entry.Reason, string(payload), nullableCycleID(entry.CycleID))
	if err != nil {
		return 0, fmt.Errorf("append audit record: %w", err)
	}
	return result.LastInsertId()
}

// HasPriorSuccess reports whether an action key already has a successful or indeterminate audit entry.
func (s *Store) HasPriorSuccess(ctx context.Context, dedupeKey string) (bool, error) {
	var found int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_log WHERE dedupe_key=? AND status IN ('succeeded', 'indeterminate'))`, dedupeKey).Scan(&found)
	return found != 0, err
}

// AuditLog returns append-only action history, newest first, up to limit entries.
func (s *Store) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, recorded_at, repository, action, mode, status, dedupe_key, url,
		issue_number, pr_number, error_code, reason, metadata, COALESCE(cycle_id, 0) FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read audit log: %w", err)
	}
	defer func() { _ = rows.Close() }() // Entries are copied before returning.
	entries := []AuditEntry{}
	for rows.Next() {
		var entry AuditEntry
		var metadata string
		if err := rows.Scan(&entry.ID, &entry.RecordedAt, &entry.Repository, &entry.Action, &entry.Mode, &entry.Status,
			&entry.DedupeKey, &entry.URL, &entry.IssueNumber, &entry.PRNumber, &entry.ErrorCode, &entry.Reason, &metadata, &entry.CycleID); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		entry.Metadata = json.RawMessage(metadata)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func documentReference(id int64) string { return "db://documents/" + strconv.FormatInt(id, 10) }

func parseDocumentReference(reference string) (int64, error) {
	const prefix = "db://documents/"
	if !strings.HasPrefix(reference, prefix) {
		return 0, fmt.Errorf("invalid database document reference %q", reference)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(reference, prefix), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid database document reference %q", reference)
	}
	return id, nil
}

func auditFields(record map[string]any) AuditEntry {
	entry := AuditEntry{
		CycleID:    cycleID(record["cycle_id"]),
		RecordedAt: text(record["recorded_at"]), Repository: text(record["repo"]), Action: text(record["action"]),
		Mode: text(record["mode"]), Status: text(record["status"]), DedupeKey: text(record["dedupe_key"]),
		IssueNumber: text(record["issue_number"]), PRNumber: text(record["pr_number"]), ErrorCode: text(record["error_code"]),
		Reason: firstText(record, "reason", "message"),
	}
	entry.URL = firstText(record, "url", "pr_url", "issue_url", "run_url", "api_endpoint")
	if entry.RecordedAt == "" {
		entry.RecordedAt = now()
	}
	return entry
}

func cycleID(value any) int64 {
	switch current := value.(type) {
	case int64:
		return current
	case int:
		return int64(current)
	case float64:
		return int64(current)
	case json.Number:
		result, _ := current.Int64()
		return result
	default:
		result, _ := strconv.ParseInt(fmt.Sprint(value), 10, 64)
		return result
	}
}

func nullableCycleID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func firstText(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := text(record[key]); value != "" {
			return value
		}
	}
	return ""
}

func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func now() string { return time.Now().UTC().Truncate(time.Second).Format(time.RFC3339) }
