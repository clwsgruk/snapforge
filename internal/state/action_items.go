package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var (
	errIncompleteActionIdentity  = errors.New("action identity, repository, binding hash, and nonce are required")
	errUnsupportedActionDecision = errors.New("unsupported action decision")
	errGuidanceTooLong           = errors.New("decision guidance exceeds 4000 characters")
	errStaleActionItem           = errors.New("action item is stale, expired, or already decided")
)

// CreateActionItem persists a dashboard decision with an immutable binding and nonce.
func (s *Store) CreateActionItem(ctx context.Context, item harness.ActionItem) error {
	if item.ID == "" || item.Repository == "" || item.BindingHash == "" || item.Nonce == "" {
		return errIncompleteActionIdentity
	}

	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}

	if item.State == "" {
		item.State = harness.ActionPending
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create action item: %w", err)
	}

	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.

	if item.FindingID != "" && (item.Kind == "classification-review" || item.Kind == "blocked-failure") {
		_, execContextErr := tx.ExecContext(ctx, `UPDATE action_items SET state='invalidated' WHERE finding_id=? AND id<>? AND state='pending'
			AND kind IN ('classification-review', 'blocked-failure')`, item.FindingID, item.ID)
		if execContextErr != nil {
			return fmt.Errorf("invalidate superseded triage action items: %w", execContextErr)
		}
	}

	_, insertErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO action_items(id, kind, repository, finding_id, execution_id, proposal_id, title, summary,
		state, binding_hash, nonce, created_at, expires_at, decided_at, decided_by, guidance)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.Kind, item.Repository, item.FindingID,
		item.ExecutionID, item.ProposalID, item.Title, item.Summary, item.State, item.BindingHash, item.Nonce,
		formatTimestamp(item.CreatedAt), formatTimestamp(item.ExpiresAt), formatTimestamp(item.DecidedAt), item.DecidedBy, item.Guidance)
	if insertErr != nil {
		return fmt.Errorf("create action item: %w", insertErr)
	}

	_, queueInvalidatedDecisionsErr := queueInvalidatedDecisions(ctx, tx)
	if queueInvalidatedDecisionsErr != nil {
		return queueInvalidatedDecisionsErr
	}

	commitErr := tx.Commit()
	if commitErr != nil {
		return fmt.Errorf("commit create action item: %w", commitErr)
	}

	return nil
}

// QueueInvalidatedDecisions durably dismisses superseded classification
// reviews so workflows do not remain blocked on decisions which can no longer
// be made in the dashboard.
func (s *Store) QueueInvalidatedDecisions(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin invalidated decision reconciliation: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.

	_, invalidateResolvedTriageActionsErr := invalidateResolvedTriageActions(ctx, tx, "")
	if invalidateResolvedTriageActionsErr != nil {
		return 0, invalidateResolvedTriageActionsErr
	}

	queued, err := queueInvalidatedDecisions(ctx, tx)
	if err != nil {
		return 0, err
	}

	commitErr := tx.Commit()
	if commitErr != nil {
		return 0, fmt.Errorf("commit invalidated decision reconciliation: %w", commitErr)
	}

	return queued, nil
}

func invalidateResolvedTriageActions(ctx context.Context, tx *sql.Tx, repository string) (int, error) {
	query := `UPDATE action_items SET state='invalidated' WHERE state='pending'
		AND kind IN ('classification-review', 'blocked-failure')
		AND EXISTS (SELECT 1 FROM findings WHERE findings.id=action_items.finding_id AND findings.status='resolved')`
	arguments := []any{}

	if repository != "" {
		query += ` AND action_items.repository=?`

		arguments = append(arguments, repository)
	}

	result, err := tx.ExecContext(ctx, query, arguments...)
	if err != nil {
		return 0, fmt.Errorf("invalidate resolved triage action items: %w", err)
	}

	changed, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count invalidated triage action items: %w", err)
	}

	return int(changed), nil
}

func queueInvalidatedDecisions(ctx context.Context, tx *sql.Tx) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, execution_id, nonce, binding_hash FROM action_items
		WHERE kind='classification-review' AND state='invalidated' AND execution_id<>''
		AND NOT EXISTS (SELECT 1 FROM decision_outbox WHERE decision_outbox.action_id=action_items.id)
		ORDER BY created_at`)
	if err != nil {
		return 0, fmt.Errorf("list invalidated classification reviews: %w", err)
	}

	type invalidatedAction struct {
		id          string
		executionID string
		nonce       string
		bindingHash string
	}

	actions := []invalidatedAction{}

	for rows.Next() {
		var action invalidatedAction

		scanErr := rows.Scan(&action.id, &action.executionID, &action.nonce, &action.bindingHash)
		if scanErr != nil {
			_ = rows.Close() // The scan error remains the actionable database failure.

			return 0, fmt.Errorf("scan invalidated classification review: %w", scanErr)
		}

		actions = append(actions, action)
	}

	closeErr := rows.Close()
	if closeErr != nil {
		return 0, fmt.Errorf("close invalidated classification reviews: %w", closeErr)
	}

	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate invalidated classification reviews: %w", err)
	}

	timestamp := now()

	for _, action := range actions {
		payload, err := json.Marshal(harness.Decision{
			ActionID:    action.id,
			Nonce:       action.nonce,
			BindingHash: action.bindingHash,
			State:       harness.ActionRejected,
			Actor:       "snapforge",
			Guidance:    "Superseded by a newer classification.",
		})
		if err != nil {
			return 0, fmt.Errorf("encode invalidated decision %s: %w", action.id, err)
		}

		_, execContextErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO decision_outbox(action_id, execution_id, payload, created_at)
			VALUES(?, ?, ?, ?)`, action.id, action.executionID, string(payload), timestamp)
		if execContextErr != nil {
			return 0, fmt.Errorf("queue invalidated decision %s: %w", action.id, execContextErr)
		}
	}

	return len(actions), nil
}

// ActionItems returns dashboard decisions newest first.
func (s *Store) ActionItems(ctx context.Context, state harness.ActionState, limit int) ([]harness.ActionItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	query, arguments := actionItemSelect, []any{}
	if state != "" {
		query += ` WHERE state=?`

		arguments = append(arguments, state)
	}

	query += ` ORDER BY created_at DESC, id LIMIT ?`

	arguments = append(arguments, limit)

	rows, err := s.db.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("list action items: %w", err)
	}

	defer func() { _ = rows.Close() }() // Results are copied before return.

	result := []harness.ActionItem{}

	for rows.Next() {
		item, err := scanActionItem(rows)
		if err != nil {
			return nil, err
		}

		result = append(result, item)
	}

	return result, rows.Err()
}

// DecideActionItem atomically resolves a still-current dashboard decision.
func (s *Store) DecideActionItem(ctx context.Context, decision harness.Decision) (harness.ActionItem, error) {
	if decision.State != harness.ActionApproved && decision.State != harness.ActionRejected && decision.State != harness.ActionRevision && decision.State != harness.ActionAcknowledged {
		return harness.ActionItem{}, errUnsupportedActionDecision
	}

	if len(decision.Guidance) > 4000 {
		return harness.ActionItem{}, errGuidanceTooLong
	}

	timestamp := time.Now().UTC()

	payload, err := json.Marshal(decision)
	if err != nil {
		return harness.ActionItem{}, fmt.Errorf("encode action decision: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return harness.ActionItem{}, fmt.Errorf("begin action decision: %w", err)
	}

	defer func() { _ = tx.Rollback() }() // Rollback is harmless after commit.

	result, err := tx.ExecContext(ctx, `UPDATE action_items SET state=?, decided_at=?, decided_by=?, guidance=?
		WHERE id=? AND state='pending' AND nonce=? AND binding_hash=? AND (expires_at='' OR expires_at>?)`, decision.State,
		formatTimestamp(timestamp), decision.Actor, decision.Guidance, decision.ActionID, decision.Nonce, decision.BindingHash, formatTimestamp(timestamp))
	if err != nil {
		return harness.ActionItem{}, fmt.Errorf("decide action item: %w", err)
	}

	changed, err := result.RowsAffected()
	if err != nil {
		return harness.ActionItem{}, fmt.Errorf("count action decision update: %w", err)
	}

	if changed != 1 {
		return harness.ActionItem{}, errStaleActionItem
	}

	item, err := scanActionItem(tx.QueryRowContext(ctx, actionItemSelect+` WHERE id=?`, decision.ActionID))
	if err != nil {
		return harness.ActionItem{}, err
	}

	if item.ExecutionID != "" && item.Kind != "blocked-failure" {
		_, execContextErr := tx.ExecContext(ctx, `INSERT INTO decision_outbox(action_id, execution_id, payload, created_at)
			VALUES(?, ?, ?, ?)`, item.ID, item.ExecutionID, string(payload), formatTimestamp(timestamp))
		if execContextErr != nil {
			return harness.ActionItem{}, fmt.Errorf("queue action decision delivery: %w", execContextErr)
		}
	}

	action := actionForDecision(item, decision)
	if action != "" && item.ExecutionID != "" {
		_, eventErr := tx.ExecContext(ctx, `INSERT INTO action_events(
			event_key, occurred_at, action, actor_type, actor_identity, execution_id, repository
		) VALUES(?, ?, ?, ?, ?, ?, ?)`, "decision:"+item.ID, formatTimestamp(timestamp), action,
			ActionActorOperator, decision.Actor, item.ExecutionID, item.Repository)
		if eventErr != nil {
			return harness.ActionItem{}, fmt.Errorf("record action decision event: %w", eventErr)
		}
	}

	commitErr := tx.Commit()
	if commitErr != nil {
		return harness.ActionItem{}, fmt.Errorf("commit action decision: %w", commitErr)
	}

	return item, nil
}

// PendingDecisions returns undelivered dashboard decisions oldest first.
func (s *Store) PendingDecisions(ctx context.Context, limit int) ([]harness.PendingDecision, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}

	rows, err := s.db.QueryContext(ctx, `SELECT action_id, execution_id, payload FROM decision_outbox WHERE delivered_at='' ORDER BY created_at LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending decisions: %w", err)
	}

	defer func() { _ = rows.Close() }() // Results are copied before return.

	result := []harness.PendingDecision{}

	for rows.Next() {
		var (
			item    harness.PendingDecision
			payload string
		)

		scanErr := rows.Scan(&item.ActionID, &item.ExecutionID, &payload)
		if scanErr != nil {
			return nil, fmt.Errorf("scan pending decision: %w", scanErr)
		}

		item.Payload = json.RawMessage(payload)
		result = append(result, item)
	}

	return result, rows.Err()
}

// MarkDecisionDelivered records that DBOS durably accepted an outbox message.
func (s *Store) MarkDecisionDelivered(ctx context.Context, actionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE decision_outbox SET delivered_at=? WHERE action_id=?`, now(), actionID)

	return err
}

const actionItemSelect = `SELECT id, kind, repository, finding_id, execution_id, proposal_id, title, summary, state, binding_hash,
	nonce, created_at, expires_at, decided_at, decided_by, guidance FROM action_items`

func scanActionItem(row rowScanner) (harness.ActionItem, error) {
	var (
		item                             harness.ActionItem
		state, created, expires, decided string
	)

	err := row.Scan(&item.ID, &item.Kind, &item.Repository, &item.FindingID, &item.ExecutionID, &item.ProposalID,
		&item.Title, &item.Summary, &state, &item.BindingHash, &item.Nonce, &created, &expires, &decided, &item.DecidedBy, &item.Guidance)

	item.State = harness.ActionState(state)
	if err == nil {
		err = parseTimestamps(
			timestampField{name: "created_at", source: created, target: &item.CreatedAt},
			timestampField{name: "expires_at", source: expires, target: &item.ExpiresAt},
			timestampField{name: "decided_at", source: decided, target: &item.DecidedAt},
		)
	}

	return item, err
}
