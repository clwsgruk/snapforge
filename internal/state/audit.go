package state

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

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
		result, _ := current.Int64() // Invalid legacy values intentionally map to the absent cycle ID.
		return result
	default:
		result, _ := strconv.ParseInt(fmt.Sprint(value), 10, 64) // Invalid legacy values intentionally map to the absent cycle ID.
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
