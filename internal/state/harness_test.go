package state

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestDecisionIsBoundSingleUseAndQueuedTransactionally(t *testing.T) {
	store := newTestStore(t)

	now := time.Now().UTC()
	item := harness.ActionItem{
		ID: "action-1", Kind: "remediation-approval", Repository: "snapcrafters/example",
		ExecutionID: "workflow-1", Title: "Approve", Summary: "Validated patch", State: harness.ActionPending,
		BindingHash: "binding", Nonce: "nonce", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}

	createActionItemErr := store.CreateActionItem(t.Context(), item)
	if createActionItemErr != nil {
		t.Fatalf("CreateActionItem() failed: %v", createActionItemErr)
	}

	wrong := harness.Decision{ActionID: item.ID, Nonce: "wrong", BindingHash: item.BindingHash, State: harness.ActionApproved, Actor: "jon@example.com"}

	_, decideActionItemErr := store.DecideActionItem(t.Context(), wrong)
	if !errors.Is(decideActionItemErr, errStaleActionItem) {
		t.Errorf("DecideActionItem(wrong nonce) error = %v, want stale action", decideActionItemErr)
	}

	decision := harness.Decision{ActionID: item.ID, Nonce: item.Nonce, BindingHash: item.BindingHash, State: harness.ActionApproved, Actor: "jon@example.com"}

	decided, err := store.DecideActionItem(t.Context(), decision)
	if err != nil {
		t.Fatalf("DecideActionItem() failed: %v", err)
	}

	if decided.State != harness.ActionApproved {
		t.Errorf("decided State = %q, want approved", decided.State)
	}

	if decided.DecidedBy != decision.Actor {
		t.Errorf("DecidedBy = %q, want %q", decided.DecidedBy, decision.Actor)
	}

	events, err := store.ActionEvents(t.Context(), ActionEventQuery{})
	if err != nil {
		t.Fatalf("ActionEvents() failed: %v", err)
	}

	if len(events.Events) != 1 {
		t.Fatalf("ActionEvents() count = %d, want 1", len(events.Events))
	}

	if events.Events[0].Action != "approved-remediation" {
		t.Errorf("event Action = %q, want approved-remediation", events.Events[0].Action)
	}

	if events.Events[0].ActorIdentity != decision.Actor {
		t.Errorf("event ActorIdentity = %q, want %q", events.Events[0].ActorIdentity, decision.Actor)
	}

	_, decideActionItemErr2 := store.DecideActionItem(t.Context(), decision)
	if !errors.Is(decideActionItemErr2, errStaleActionItem) {
		t.Errorf("DecideActionItem(replay) error = %v, want stale action", decideActionItemErr2)
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil {
		t.Fatalf("PendingDecisions() failed: %v", err)
	}

	if len(pending) != 1 {
		t.Fatalf("PendingDecisions() count = %d, want 1", len(pending))
	}

	if pending[0].ExecutionID != item.ExecutionID {
		t.Errorf("pending ExecutionID = %q, want %q", pending[0].ExecutionID, item.ExecutionID)
	}

	markDecisionDeliveredErr := store.MarkDecisionDelivered(t.Context(), item.ID)
	if markDecisionDeliveredErr != nil {
		t.Fatalf("MarkDecisionDelivered() failed: %v", markDecisionDeliveredErr)
	}

	pending, err = store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("PendingDecisions() after delivery = %#v, %v", pending, err)
	}
}

func TestSupersededClassificationReviewQueuesDismissal(t *testing.T) {
	store := newTestStore(t)

	old := harness.ActionItem{
		ID: "review-old", Kind: "classification-review", Repository: "snapcrafters/example",
		FindingID: "finding-1", ExecutionID: "finding-workflow-old", Title: "Classify", State: harness.ActionPending,
		BindingHash: "old-binding", Nonce: "old-nonce", CreatedAt: time.Now().UTC(),
	}

	createActionItemErr := store.CreateActionItem(t.Context(), old)
	if createActionItemErr != nil {
		t.Fatalf("CreateActionItem(old) failed: %v", createActionItemErr)
	}

	current := old
	current.ID, current.ExecutionID, current.BindingHash, current.Nonce = "review-current", "finding-workflow-current", "current-binding", "current-nonce"

	createActionItemErr2 := store.CreateActionItem(t.Context(), current)
	if createActionItemErr2 != nil {
		t.Fatalf("CreateActionItem(current) failed: %v", createActionItemErr2)
	}

	items, err := store.ActionItems(t.Context(), "", 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("ActionItems() = %#v, %v", items, err)
	}

	states := map[string]harness.ActionState{}
	for _, item := range items {
		states[item.ID] = item.State
	}

	if states[old.ID] != harness.ActionInvalidated || states[current.ID] != harness.ActionPending {
		t.Fatalf("action states = %#v, want old invalidated and current pending", states)
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil {
		t.Fatalf("PendingDecisions() failed: %v", err)
	}

	if len(pending) != 1 {
		t.Fatalf("PendingDecisions() count = %d, want 1", len(pending))
	}

	if pending[0].ExecutionID != old.ExecutionID {
		t.Errorf("pending ExecutionID = %q, want %q", pending[0].ExecutionID, old.ExecutionID)
	}

	var decision harness.Decision

	unmarshalErr := json.Unmarshal(pending[0].Payload, &decision)
	if unmarshalErr != nil {
		t.Fatalf("decode pending decision: %v", unmarshalErr)
	}

	if decision.ActionID != old.ID {
		t.Errorf("queued ActionID = %q, want %q", decision.ActionID, old.ID)
	}

	if decision.State != harness.ActionRejected {
		t.Errorf("queued State = %q, want rejected", decision.State)
	}

	if decision.Actor != "snapforge" {
		t.Errorf("queued Actor = %q, want snapforge", decision.Actor)
	}

	queued, err := store.QueueInvalidatedDecisions(t.Context())
	if err != nil || queued != 0 {
		t.Fatalf("QueueInvalidatedDecisions() = %d, %v, want idempotent zero", queued, err)
	}
}

func TestResolvedFindingInvalidatesAndQueuesClassificationReview(t *testing.T) {
	store := newTestStore(t)

	now := time.Now().UTC()
	finding := harness.Finding{
		ID: "finding-resolved", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "failure",
		Status: harness.FindingOpen, Summary: "failed", ObservationRef: "db://documents/1", FirstSeenAt: now, LastSeenAt: now,
	}

	upsertFindingErr := store.UpsertFinding(t.Context(), finding)
	if upsertFindingErr != nil {
		t.Fatalf("UpsertFinding() failed: %v", upsertFindingErr)
	}

	item := harness.ActionItem{
		ID: "review-resolved", Kind: "classification-review", Repository: finding.Repository, FindingID: finding.ID,
		ExecutionID: "finding-workflow", Title: "Classify", State: harness.ActionPending,
		BindingHash: "binding", Nonce: "nonce", CreatedAt: now,
	}

	createActionItemErr := store.CreateActionItem(t.Context(), item)
	if createActionItemErr != nil {
		t.Fatalf("CreateActionItem() failed: %v", createActionItemErr)
	}

	invalidated, err := store.ResolveMissingFindings(t.Context(), finding.Repository, nil, now.Add(time.Minute))
	if err != nil || invalidated != 1 {
		t.Fatalf("ResolveMissingFindings() invalidated=%d, err=%v", invalidated, err)
	}

	items, err := store.ActionItems(t.Context(), "", 10)
	if err != nil {
		t.Fatalf("ActionItems() failed: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("ActionItems() count = %d, want 1", len(items))
	}

	if items[0].State != harness.ActionInvalidated {
		t.Errorf("action State = %q, want invalidated", items[0].State)
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil {
		t.Fatalf("PendingDecisions() failed: %v", err)
	}

	if len(pending) != 1 {
		t.Fatalf("PendingDecisions() count = %d, want 1", len(pending))
	}

	if pending[0].ExecutionID != item.ExecutionID {
		t.Errorf("pending ExecutionID = %q, want %q", pending[0].ExecutionID, item.ExecutionID)
	}
}

func TestDecisionReconciliationInvalidatesReviewForPreviouslyResolvedFinding(t *testing.T) {
	store := newTestStore(t)

	now := time.Now().UTC()
	finding := harness.Finding{
		ID: "finding-previously-resolved", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "failure",
		Status: harness.FindingOpen, Summary: "failed", ObservationRef: "db://documents/1", FirstSeenAt: now, LastSeenAt: now,
	}

	upsertFindingErr := store.UpsertFinding(t.Context(), finding)
	if upsertFindingErr != nil {
		t.Fatalf("UpsertFinding() failed: %v", upsertFindingErr)
	}

	item := harness.ActionItem{
		ID: "review-previously-resolved", Kind: "classification-review", Repository: finding.Repository, FindingID: finding.ID,
		ExecutionID: "finding-workflow", Title: "Classify", State: harness.ActionPending,
		BindingHash: "binding", Nonce: "nonce", CreatedAt: now,
	}

	createActionItemErr := store.CreateActionItem(t.Context(), item)
	if createActionItemErr != nil {
		t.Fatalf("CreateActionItem() failed: %v", createActionItemErr)
	}

	_, execContextErr := store.db.ExecContext(t.Context(), `UPDATE findings SET status='resolved', resolved_at=? WHERE id=?`, formatTimestamp(now), finding.ID)
	if execContextErr != nil {
		t.Fatalf("simulate previously resolved finding: %v", execContextErr)
	}

	queued, err := store.QueueInvalidatedDecisions(t.Context())
	if err != nil || queued != 1 {
		t.Fatalf("QueueInvalidatedDecisions() queued=%d, err=%v", queued, err)
	}

	items, err := store.ActionItems(t.Context(), "", 10)
	if err != nil {
		t.Fatalf("ActionItems() failed: %v", err)
	}

	if len(items) != 1 {
		t.Fatalf("ActionItems() count = %d, want 1", len(items))
	}

	if items[0].State != harness.ActionInvalidated {
		t.Errorf("action State = %q, want invalidated", items[0].State)
	}
}

func TestActiveProposalForFindingOnlyBlocksUnresolvedProposal(t *testing.T) {
	store := newTestStore(t)

	now := time.Now().UTC()
	finding := harness.Finding{
		ID: "finding-1", Repository: "snapcrafters/example", Kind: "workflow-failure",
		Fingerprint: "fingerprint", Status: harness.FindingOpen, Summary: "failed", ObservationRef: "db://document/1",
		FirstSeenAt: now, LastSeenAt: now,
	}

	upsertFindingErr := store.UpsertFinding(t.Context(), finding)
	if upsertFindingErr != nil {
		t.Fatalf("UpsertFinding() failed: %v", upsertFindingErr)
	}

	proposal := harness.Proposal{
		ID: "proposal-1", FindingID: finding.ID, ExecutionID: "remediation-1",
		Repository: finding.Repository, BaseSHA: "base", PatchRef: "patch", PatchHash: "patch-hash",
		ValidationRef: "validation", ValidationHash: "validation-hash", Status: harness.ProposalAwaitingApproval,
		CreatedAt: now, UpdatedAt: now,
	}

	saveProposalErr := store.SaveProposal(t.Context(), proposal)
	if saveProposalErr != nil {
		t.Fatalf("SaveProposal(awaiting approval) failed: %v", saveProposalErr)
	}

	active, found, err := store.ActiveProposalForFinding(t.Context(), finding.ID)
	if err != nil || !found || active.ID != proposal.ID {
		t.Fatalf("ActiveProposalForFinding() = %#v, %t, %v", active, found, err)
	}

	proposal.Status, proposal.UpdatedAt = harness.ProposalRejected, now.Add(time.Minute)

	saveProposalErr2 := store.SaveProposal(t.Context(), proposal)
	if saveProposalErr2 != nil {
		t.Fatalf("SaveProposal(rejected) failed: %v", saveProposalErr2)
	}

	_, found, err = store.ActiveProposalForFinding(t.Context(), finding.ID)
	if err != nil || found {
		t.Fatalf("ActiveProposalForFinding() after rejection found = %t, err = %v", found, err)
	}
}
