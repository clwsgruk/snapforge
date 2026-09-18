package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var errInvalidDocumentReference = errors.New("invalid database document reference")

// AppendAudit appends a structured action record to the audit log.
func (s *Store) AppendAudit(ctx context.Context, record map[string]any) (int64, error) {
	payload, err := json.Marshal(record)
	if err != nil {
		return 0, fmt.Errorf("encode audit metadata: %w", err)
	}

	entry := auditFields(record)

	result, err := s.db.ExecContext(ctx, `INSERT INTO audit_log(
		recorded_at, repository, action, mode, status, dedupe_key, url, issue_number, pr_number, error_code, reason, metadata
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, entry.RecordedAt, entry.Repository, entry.Action, entry.Mode, entry.Status,
		entry.DedupeKey, entry.URL, entry.IssueNumber, entry.PRNumber, entry.ErrorCode, entry.Reason, string(payload))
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
		issue_number, pr_number, error_code, reason, metadata FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read audit log: %w", err)
	}

	defer func() { _ = rows.Close() }() // Entries are copied before returning.

	entries := []AuditEntry{}

	for rows.Next() {
		var (
			entry    AuditEntry
			metadata string
		)

		scanErr := rows.Scan(&entry.ID, &entry.RecordedAt, &entry.Repository, &entry.Action, &entry.Mode, &entry.Status,
			&entry.DedupeKey, &entry.URL, &entry.IssueNumber, &entry.PRNumber, &entry.ErrorCode, &entry.Reason, &metadata)
		if scanErr != nil {
			return nil, fmt.Errorf("scan audit log: %w", scanErr)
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
		return 0, fmt.Errorf("%w %q", errInvalidDocumentReference, reference)
	}

	id, err := strconv.ParseInt(strings.TrimPrefix(reference, prefix), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w %q", errInvalidDocumentReference, reference)
	}

	return id, nil
}

func auditFields(record map[string]any) AuditEntry {
	entry := AuditEntry{
		RecordedAt: text(record["recorded_at"]), Repository: text(record["repo"]), Action: text(record["action"]),
		Mode: text(record["mode"]), Status: text(record["status"]), DedupeKey: text(record["dedupe_key"]),
		IssueNumber: text(record["issue_number"]), PRNumber: text(record["pr_number"]), ErrorCode: text(record["error_code"]),
		Reason: text(record["reason"]),
	}

	entry.URL = text(record["url"])
	if entry.RecordedAt == "" {
		entry.RecordedAt = now()
	}

	return entry
}

func text(value any) string {
	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

func now() string { return time.Now().UTC().Truncate(time.Second).Format(time.RFC3339) }
