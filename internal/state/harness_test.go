package state

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestDecisionIsBoundSingleUseAndQueuedTransactionally(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() }) // TempDir cleanup remains authoritative for this test database.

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
	if decideActionItemErr == nil {
		t.Fatal("DecideActionItem() wrong nonce error = nil")
	}

	decision := harness.Decision{ActionID: item.ID, Nonce: item.Nonce, BindingHash: item.BindingHash, State: harness.ActionApproved, Actor: "jon@example.com"}

	decided, err := store.DecideActionItem(t.Context(), decision)
	if err != nil || decided.State != harness.ActionApproved || decided.DecidedBy != decision.Actor {
		t.Fatalf("DecideActionItem() = %#v, %v", decided, err)
	}

	events, err := store.ActionEvents(t.Context(), ActionEventQuery{})
	if err != nil || len(events.Events) != 1 || events.Events[0].Action != "approved-remediation" || events.Events[0].ActorIdentity != decision.Actor {
		t.Fatalf("ActionEvents() = %#v, %v", events.Events, err)
	}

	_, decideActionItemErr2 := store.DecideActionItem(t.Context(), decision)
	if decideActionItemErr2 == nil {
		t.Fatal("DecideActionItem() replay error = nil")
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].ExecutionID != item.ExecutionID {
		t.Fatalf("PendingDecisions() = %#v, %v", pending, err)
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
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() }) // TempDir cleanup remains authoritative for this test database.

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
	if err != nil || len(pending) != 1 || pending[0].ExecutionID != old.ExecutionID {
		t.Fatalf("PendingDecisions() = %#v, %v", pending, err)
	}

	var decision harness.Decision

	unmarshalErr := json.Unmarshal(pending[0].Payload, &decision)
	if unmarshalErr != nil {
		t.Fatalf("decode pending decision: %v", unmarshalErr)
	}

	if decision.ActionID != old.ID || decision.State != harness.ActionRejected || decision.Actor != "snapforge" {
		t.Fatalf("queued decision = %#v", decision)
	}

	queued, err := store.QueueInvalidatedDecisions(t.Context())
	if err != nil || queued != 0 {
		t.Fatalf("QueueInvalidatedDecisions() = %d, %v, want idempotent zero", queued, err)
	}
}

func TestResolvedFindingInvalidatesAndQueuesClassificationReview(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() })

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
	if err != nil || len(items) != 1 || items[0].State != harness.ActionInvalidated {
		t.Fatalf("ActionItems() = %#v, %v", items, err)
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].ExecutionID != item.ExecutionID {
		t.Fatalf("PendingDecisions() = %#v, %v", pending, err)
	}
}

func TestDecisionReconciliationInvalidatesReviewForPreviouslyResolvedFinding(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() })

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
	if err != nil || len(items) != 1 || items[0].State != harness.ActionInvalidated {
		t.Fatalf("ActionItems() = %#v, %v", items, err)
	}
}

func TestActiveProposalForFindingOnlyBlocksUnresolvedProposal(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() }) // TempDir cleanup remains authoritative for this test database.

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
