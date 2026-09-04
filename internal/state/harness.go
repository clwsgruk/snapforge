package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

// UpsertFinding records the latest observation while preserving stable identity and first-seen time.
func (s *Store) UpsertFinding(ctx context.Context, finding harness.Finding) error {
	if finding.ID == "" || finding.Repository == "" || finding.Fingerprint == "" || finding.ObservationRef == "" {
		return errors.New("finding ID, repository, fingerprint, and observation reference are required")
	}
	if finding.FirstSeenAt.IsZero() {
		finding.FirstSeenAt = time.Now().UTC()
	}
	if finding.LastSeenAt.IsZero() {
		finding.LastSeenAt = finding.FirstSeenAt
	}
	if finding.Status == "" {
		finding.Status = harness.FindingOpen
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO findings(id, repository, kind, fingerprint, status, summary, source_url, observation_ref, first_seen_at, last_seen_at, resolved_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(repository, fingerprint) DO UPDATE SET status='open', summary=excluded.summary, source_url=excluded.source_url,
		observation_ref=excluded.observation_ref, last_seen_at=excluded.last_seen_at, resolved_at=''`, finding.ID, finding.Repository,
		finding.Kind, finding.Fingerprint, finding.Status, finding.Summary, finding.SourceURL, finding.ObservationRef,
		formatTimestamp(finding.FirstSeenAt), formatTimestamp(finding.LastSeenAt), formatTimestamp(finding.ResolvedAt))
	if err != nil {
		return fmt.Errorf("upsert finding: %w", err)
	}
	return nil
}

// ResolveMissingFindings resolves open repository findings not present in seenIDs.
func (s *Store) ResolveMissingFindings(ctx context.Context, repository string, seenIDs []string, resolvedAt time.Time) error {
	if repository == "" {
		return errors.New("repository is required")
	}
	query := `UPDATE findings SET status='resolved', resolved_at=? WHERE repository=? AND status='open'`
	arguments := []any{formatTimestamp(resolvedAt), repository}
	if len(seenIDs) > 0 {
		query += ` AND id NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(seenIDs)), ",") + `)`
		for _, id := range seenIDs {
			arguments = append(arguments, id)
		}
	}
	_, err := s.db.ExecContext(ctx, query, arguments...)
	return err
}

// Findings returns recent findings, optionally restricted to one lifecycle state.
func (s *Store) Findings(ctx context.Context, status harness.FindingStatus, limit int) ([]harness.Finding, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query, arguments := findingSelect, []any{}
	if status != "" {
		query += ` WHERE status=?`
		arguments = append(arguments, status)
	}
	query += ` ORDER BY last_seen_at DESC, id LIMIT ?`
	arguments = append(arguments, limit)
	rows, err := s.db.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	defer func() { _ = rows.Close() }() // Results are copied before return.
	result := []harness.Finding{}
	for rows.Next() {
		finding, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, finding)
	}
	return result, rows.Err()
}

// Finding returns one durable maintenance finding by ID.
func (s *Store) Finding(ctx context.Context, id string) (harness.Finding, error) {
	return scanFinding(s.db.QueryRowContext(ctx, findingSelect+` WHERE id=?`, id))
}

// AddClassification appends an immutable classification revision.
func (s *Store) AddClassification(ctx context.Context, classification harness.Classification) error {
	if classification.ID == "" || classification.FindingID == "" || classification.Repository == "" || classification.ClassifierID == "" {
		return errors.New("classification identity, finding, repository, and classifier are required")
	}
	if classification.Confidence < 0 || classification.Confidence > 1 {
		return errors.New("classification confidence must be between zero and one")
	}
	evidence, err := json.Marshal(classification.Evidence)
	if err != nil {
		return fmt.Errorf("encode classification evidence: %w", err)
	}
	if classification.CreatedAt.IsZero() {
		classification.CreatedAt = time.Now().UTC()
	}
	if classification.Revision <= 0 {
		if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision), 0)+1 FROM classifications WHERE finding_id=?`, classification.FindingID).Scan(&classification.Revision); err != nil {
			return fmt.Errorf("select classification revision: %w", err)
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO classifications(id, finding_id, repository, revision, classifier_id, disposition, confidence, summary, evidence, authoritative, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, classification.ID, classification.FindingID, classification.Repository,
		classification.Revision, classification.ClassifierID, classification.Disposition, classification.Confidence,
		classification.Summary, string(evidence), classification.Authoritative, formatTimestamp(classification.CreatedAt))
	if err != nil {
		return fmt.Errorf("add classification: %w", err)
	}
	return nil
}

// Classifications returns immutable revisions newest first.
func (s *Store) Classifications(ctx context.Context, findingID string, limit int) ([]harness.Classification, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := classificationSelect
	arguments := []any{}
	if findingID != "" {
		query += ` WHERE finding_id=?`
		arguments = append(arguments, findingID)
	}
	query += ` ORDER BY created_at DESC, revision DESC LIMIT ?`
	arguments = append(arguments, limit)
	rows, err := s.db.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("list classifications: %w", err)
	}
	defer func() { _ = rows.Close() }() // Results are copied before return.
	result := []harness.Classification{}
	for rows.Next() {
		item, err := scanClassification(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// SaveProposal creates or updates a proposal without weakening immutable binding fields.
func (s *Store) SaveProposal(ctx context.Context, proposal harness.Proposal) error {
	if proposal.ID == "" || proposal.FindingID == "" || proposal.ExecutionID == "" || proposal.Repository == "" {
		return errors.New("proposal identity, finding, execution, and repository are required")
	}
	if proposal.CreatedAt.IsZero() {
		proposal.CreatedAt = time.Now().UTC()
	}
	if proposal.UpdatedAt.IsZero() {
		proposal.UpdatedAt = proposal.CreatedAt
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO proposals(id, finding_id, execution_id, repository, base_sha, patch_ref, patch_hash,
		validation_ref, validation_hash, staging_repository, staging_branch, staging_commit_sha, pull_request_url, status, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET staging_repository=excluded.staging_repository, staging_branch=excluded.staging_branch,
		staging_commit_sha=excluded.staging_commit_sha, pull_request_url=excluded.pull_request_url, status=excluded.status, updated_at=excluded.updated_at
		WHERE proposals.base_sha=excluded.base_sha AND proposals.patch_hash=excluded.patch_hash AND proposals.validation_hash=excluded.validation_hash`,
		proposal.ID, proposal.FindingID, proposal.ExecutionID, proposal.Repository, proposal.BaseSHA, proposal.PatchRef, proposal.PatchHash,
		proposal.ValidationRef, proposal.ValidationHash, proposal.StagingRepository, proposal.StagingBranch, proposal.StagingCommitSHA,
		proposal.PullRequestURL, proposal.Status, formatTimestamp(proposal.CreatedAt), formatTimestamp(proposal.UpdatedAt))
	if err != nil {
		return fmt.Errorf("save proposal: %w", err)
	}
	return nil
}

// Proposal returns one remediation proposal.
func (s *Store) Proposal(ctx context.Context, id string) (harness.Proposal, error) {
	return scanProposal(s.db.QueryRowContext(ctx, proposalSelect+` WHERE id=?`, id))
}

// ActiveProposalForFinding returns the newest proposal which still owns the
// remediation lifecycle for a finding. Rejected, submitted, and invalidated
// proposals do not prevent a later remediation attempt.
func (s *Store) ActiveProposalForFinding(ctx context.Context, findingID string) (harness.Proposal, bool, error) {
	proposal, err := scanProposal(s.db.QueryRowContext(ctx, proposalSelect+`
		WHERE finding_id=? AND status IN ('awaiting-approval', 'approved')
		ORDER BY updated_at DESC LIMIT 1`, findingID))
	if errors.Is(err, sql.ErrNoRows) {
		return harness.Proposal{}, false, nil
	}
	if err != nil {
		return harness.Proposal{}, false, fmt.Errorf("find active remediation proposal: %w", err)
	}
	return proposal, true, nil
}

// CreateActionItem persists a dashboard decision with an immutable binding and nonce.
func (s *Store) CreateActionItem(ctx context.Context, item harness.ActionItem) error {
	if item.ID == "" || item.Repository == "" || item.BindingHash == "" || item.Nonce == "" {
		return errors.New("action identity, repository, binding hash, and nonce are required")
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
		if _, err := tx.ExecContext(ctx, `UPDATE action_items SET state='invalidated' WHERE finding_id=? AND id<>? AND state='pending'
			AND kind IN ('classification-review', 'blocked-failure')`, item.FindingID, item.ID); err != nil {
			return fmt.Errorf("invalidate superseded triage action items: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO action_items(id, kind, repository, finding_id, execution_id, proposal_id, title, summary,
		state, binding_hash, nonce, created_at, expires_at, decided_at, decided_by, guidance)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.Kind, item.Repository, item.FindingID,
		item.ExecutionID, item.ProposalID, item.Title, item.Summary, item.State, item.BindingHash, item.Nonce,
		formatTimestamp(item.CreatedAt), formatTimestamp(item.ExpiresAt), formatTimestamp(item.DecidedAt), item.DecidedBy, item.Guidance); err != nil {
		return fmt.Errorf("create action item: %w", err)
	}
	if _, err := queueInvalidatedDecisions(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit create action item: %w", err)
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
	queued, err := queueInvalidatedDecisions(ctx, tx)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit invalidated decision reconciliation: %w", err)
	}
	return queued, nil
}

func queueInvalidatedDecisions(ctx context.Context, tx *sql.Tx) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, execution_id, nonce, binding_hash FROM action_items
		WHERE kind='classification-review' AND state='invalidated' AND execution_id<>''
		AND NOT EXISTS (SELECT 1 FROM decision_outbox WHERE decision_outbox.action_id=action_items.id)
		ORDER BY created_at`)
	if err != nil {
		return 0, fmt.Errorf("list invalidated classification reviews: %w", err)
	}
	type invalidatedAction struct{ id, executionID, nonce, bindingHash string }
	actions := []invalidatedAction{}
	for rows.Next() {
		var action invalidatedAction
		if err := rows.Scan(&action.id, &action.executionID, &action.nonce, &action.bindingHash); err != nil {
			_ = rows.Close() // The scan error remains the actionable database failure.
			return 0, fmt.Errorf("scan invalidated classification review: %w", err)
		}
		actions = append(actions, action)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close invalidated classification reviews: %w", err)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate invalidated classification reviews: %w", err)
	}
	timestamp := now()
	for _, action := range actions {
		payload, err := json.Marshal(harness.Decision{
			ActionID: action.id, Nonce: action.nonce, BindingHash: action.bindingHash,
			State: harness.ActionRejected, Actor: "snapforge", Guidance: "Superseded by a newer classification.",
		})
		if err != nil {
			return 0, fmt.Errorf("encode invalidated decision %s: %w", action.id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO decision_outbox(action_id, execution_id, payload, created_at)
			VALUES(?, ?, ?, ?)`, action.id, action.executionID, string(payload), timestamp); err != nil {
			return 0, fmt.Errorf("queue invalidated decision %s: %w", action.id, err)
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
		return harness.ActionItem{}, errors.New("unsupported action decision")
	}
	if len(decision.Guidance) > 4000 {
		return harness.ActionItem{}, errors.New("decision guidance exceeds 4000 characters")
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
	if err != nil || changed != 1 {
		return harness.ActionItem{}, errors.New("action item is stale, expired, or already decided")
	}
	item, err := scanActionItem(tx.QueryRowContext(ctx, actionItemSelect+` WHERE id=?`, decision.ActionID))
	if err != nil {
		return harness.ActionItem{}, err
	}
	if item.ExecutionID != "" && item.Kind != "blocked-failure" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO decision_outbox(action_id, execution_id, payload, created_at)
			VALUES(?, ?, ?, ?)`, item.ID, item.ExecutionID, string(payload), formatTimestamp(timestamp)); err != nil {
			return harness.ActionItem{}, fmt.Errorf("queue action decision delivery: %w", err)
		}
	}
	action := actionForDecision(item, decision)
	if action != "" && item.ExecutionID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO action_events(
			event_key, occurred_at, action, actor_type, actor_identity, execution_id, repository
		) VALUES(?, ?, ?, ?, ?, ?, ?)`, "decision:"+item.ID, formatTimestamp(timestamp), action,
			ActionActorOperator, decision.Actor, item.ExecutionID, item.Repository); err != nil {
			return harness.ActionItem{}, fmt.Errorf("record action decision event: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return harness.ActionItem{}, fmt.Errorf("commit action decision: %w", err)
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
		var item harness.PendingDecision
		var payload string
		if err := rows.Scan(&item.ActionID, &item.ExecutionID, &payload); err != nil {
			return nil, fmt.Errorf("scan pending decision: %w", err)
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

const (
	findingSelect        = `SELECT id, repository, kind, fingerprint, status, summary, source_url, observation_ref, first_seen_at, last_seen_at, resolved_at FROM findings`
	classificationSelect = `SELECT id, finding_id, repository, revision, classifier_id, disposition, confidence, summary, evidence, authoritative, created_at FROM classifications`
	proposalSelect       = `SELECT id, finding_id, execution_id, repository, base_sha, patch_ref, patch_hash, validation_ref, validation_hash,
	staging_repository, staging_branch, staging_commit_sha, pull_request_url, status, created_at, updated_at FROM proposals`
)

const actionItemSelect = `SELECT id, kind, repository, finding_id, execution_id, proposal_id, title, summary, state, binding_hash,
	nonce, created_at, expires_at, decided_at, decided_by, guidance FROM action_items`

func scanFinding(row rowScanner) (harness.Finding, error) {
	var item harness.Finding
	var status, first, last, resolved string
	err := row.Scan(&item.ID, &item.Repository, &item.Kind, &item.Fingerprint, &status, &item.Summary, &item.SourceURL,
		&item.ObservationRef, &first, &last, &resolved)
	item.Status = harness.FindingStatus(status)
	if err == nil {
		err = parseTimestamps(map[string]*time.Time{first: &item.FirstSeenAt, last: &item.LastSeenAt, resolved: &item.ResolvedAt})
	}
	return item, err
}

func scanClassification(row rowScanner) (harness.Classification, error) {
	var item harness.Classification
	var disposition, evidence, created string
	var authoritative int
	err := row.Scan(&item.ID, &item.FindingID, &item.Repository, &item.Revision, &item.ClassifierID, &disposition,
		&item.Confidence, &item.Summary, &evidence, &authoritative, &created)
	if err != nil {
		return item, err
	}
	item.Disposition, item.Authoritative = harness.Disposition(disposition), authoritative != 0
	if err := json.Unmarshal([]byte(evidence), &item.Evidence); err != nil {
		return item, err
	}
	item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return item, err
}

func scanProposal(row rowScanner) (harness.Proposal, error) {
	var item harness.Proposal
	var status, created, updated string
	err := row.Scan(&item.ID, &item.FindingID, &item.ExecutionID, &item.Repository, &item.BaseSHA, &item.PatchRef,
		&item.PatchHash, &item.ValidationRef, &item.ValidationHash, &item.StagingRepository, &item.StagingBranch,
		&item.StagingCommitSHA, &item.PullRequestURL, &status, &created, &updated)
	item.Status = harness.ProposalStatus(status)
	if err == nil {
		err = parseTimestamps(map[string]*time.Time{created: &item.CreatedAt, updated: &item.UpdatedAt})
	}
	return item, err
}

func scanActionItem(row rowScanner) (harness.ActionItem, error) {
	var item harness.ActionItem
	var state, created, expires, decided string
	err := row.Scan(&item.ID, &item.Kind, &item.Repository, &item.FindingID, &item.ExecutionID, &item.ProposalID,
		&item.Title, &item.Summary, &state, &item.BindingHash, &item.Nonce, &created, &expires, &decided, &item.DecidedBy, &item.Guidance)
	item.State = harness.ActionState(state)
	if err == nil {
		err = parseTimestamps(map[string]*time.Time{created: &item.CreatedAt, expires: &item.ExpiresAt, decided: &item.DecidedAt})
	}
	return item, err
}

func parseTimestamps(values map[string]*time.Time) error {
	for source, target := range values {
		if source == "" {
			continue
		}
		value, err := time.Parse(time.RFC3339Nano, source)
		if err != nil {
			return err
		}
		*target = value
	}
	return nil
}
