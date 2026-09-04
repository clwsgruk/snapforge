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
	"strings"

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
	if err := store.migrateClassificationDispositions(context.Background()); err != nil {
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
		`CREATE TABLE IF NOT EXISTS action_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			event_key TEXT NOT NULL UNIQUE,
			occurred_at TEXT NOT NULL,
			action TEXT NOT NULL,
			actor_type TEXT NOT NULL CHECK(actor_type IN ('snapforge', 'operator')),
			actor_identity TEXT NOT NULL,
			execution_id TEXT NOT NULL,
			repository TEXT NOT NULL DEFAULT '',
			branch TEXT NOT NULL DEFAULT '',
			commit_sha TEXT NOT NULL DEFAULT '',
			external_url TEXT NOT NULL DEFAULT '',
			external_label TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS action_events_time ON action_events(occurred_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS action_events_repository_time ON action_events(repository, occurred_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS action_events_action_time ON action_events(action, occurred_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS action_events_actor_time ON action_events(actor_identity, occurred_at DESC, id DESC)`,
		`CREATE TABLE IF NOT EXISTS artifacts (
			reference TEXT PRIMARY KEY,
			execution_id TEXT NOT NULL,
			repository TEXT NOT NULL,
			kind TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			size INTEGER NOT NULL CHECK(size >= 0),
			path TEXT NOT NULL,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL DEFAULT '',
			pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0, 1))
		)`,
		`CREATE INDEX IF NOT EXISTS artifacts_gc ON artifacts(pinned, expires_at, created_at)`,
		`CREATE TABLE IF NOT EXISTS artifact_links (
			reference TEXT NOT NULL REFERENCES artifacts(reference) ON DELETE CASCADE,
			execution_id TEXT NOT NULL,
			repository TEXT NOT NULL,
			kind TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY(reference, execution_id, kind)
		)`,
		`CREATE INDEX IF NOT EXISTS artifact_links_execution ON artifact_links(execution_id, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS findings (
			id TEXT PRIMARY KEY,
			repository TEXT NOT NULL,
			kind TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			status TEXT NOT NULL CHECK(status IN ('open', 'resolved', 'superseded')),
			summary TEXT NOT NULL,
			source_url TEXT NOT NULL DEFAULT '',
			observation_ref TEXT NOT NULL,
			first_seen_at TEXT NOT NULL,
			last_seen_at TEXT NOT NULL,
			resolved_at TEXT NOT NULL DEFAULT '',
			UNIQUE(repository, fingerprint)
		)`,
		`CREATE INDEX IF NOT EXISTS findings_repo_status ON findings(repository, status, last_seen_at DESC)`,
		`CREATE TABLE IF NOT EXISTS classifications (
			id TEXT PRIMARY KEY,
			finding_id TEXT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
			repository TEXT NOT NULL,
			revision INTEGER NOT NULL,
			classifier_id TEXT NOT NULL,
			disposition TEXT NOT NULL CHECK(disposition IN ('transient', 'non-transient', 'blocked', 'unknown')),
			confidence REAL NOT NULL CHECK(confidence >= 0 AND confidence <= 1),
			summary TEXT NOT NULL,
			evidence TEXT NOT NULL CHECK(json_valid(evidence)),
			authoritative INTEGER NOT NULL CHECK(authoritative IN (0, 1)),
			created_at TEXT NOT NULL,
			UNIQUE(finding_id, revision)
		)`,
		`CREATE INDEX IF NOT EXISTS classifications_finding_revision ON classifications(finding_id, revision DESC)`,
		`CREATE TABLE IF NOT EXISTS proposals (
			id TEXT PRIMARY KEY,
			finding_id TEXT NOT NULL REFERENCES findings(id) ON DELETE RESTRICT,
			execution_id TEXT NOT NULL,
			repository TEXT NOT NULL,
			base_sha TEXT NOT NULL,
			patch_ref TEXT NOT NULL,
			patch_hash TEXT NOT NULL,
			validation_ref TEXT NOT NULL,
			validation_hash TEXT NOT NULL,
			staging_repository TEXT NOT NULL DEFAULT '',
			staging_branch TEXT NOT NULL DEFAULT '',
			staging_commit_sha TEXT NOT NULL DEFAULT '',
			pull_request_url TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK(status IN ('preparing', 'awaiting-approval', 'rejected', 'approved', 'submitted', 'invalidated')),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS proposals_finding_updated ON proposals(finding_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS action_items (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			repository TEXT NOT NULL,
			finding_id TEXT NOT NULL DEFAULT '',
			execution_id TEXT NOT NULL DEFAULT '',
			proposal_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			summary TEXT NOT NULL,
			state TEXT NOT NULL CHECK(state IN ('pending', 'approved', 'rejected', 'revision-requested', 'acknowledged', 'invalidated')),
			binding_hash TEXT NOT NULL,
			nonce TEXT NOT NULL,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL DEFAULT '',
			decided_at TEXT NOT NULL DEFAULT '',
			decided_by TEXT NOT NULL DEFAULT '',
			guidance TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS action_items_state_created ON action_items(state, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS decision_outbox (
			action_id TEXT PRIMARY KEY REFERENCES action_items(id) ON DELETE CASCADE,
			execution_id TEXT NOT NULL,
			payload TEXT NOT NULL CHECK(json_valid(payload)),
			created_at TEXT NOT NULL,
			delivered_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS decision_outbox_delivery ON decision_outbox(delivered_at, created_at)`,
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
