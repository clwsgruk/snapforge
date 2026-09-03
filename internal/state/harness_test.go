package state

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

func TestDecisionIsBoundSingleUseAndQueuedTransactionally(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	item := harness.ActionItem{ID: "action-1", Kind: "remediation-approval", Repository: "snapcrafters/example",
		ExecutionID: "workflow-1", Title: "Approve", Summary: "Validated patch", State: harness.ActionPending,
		BindingHash: "binding", Nonce: "nonce", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := store.CreateActionItem(t.Context(), item); err != nil {
		t.Fatalf("CreateActionItem() failed: %v", err)
	}
	wrong := harness.Decision{ActionID: item.ID, Nonce: "wrong", BindingHash: item.BindingHash, State: harness.ActionApproved, Actor: "jon@example.com"}
	if _, err := store.DecideActionItem(t.Context(), wrong); err == nil {
		t.Fatal("DecideActionItem() wrong nonce error = nil")
	}
	decision := harness.Decision{ActionID: item.ID, Nonce: item.Nonce, BindingHash: item.BindingHash, State: harness.ActionApproved, Actor: "jon@example.com"}
	decided, err := store.DecideActionItem(t.Context(), decision)
	if err != nil || decided.State != harness.ActionApproved || decided.DecidedBy != decision.Actor {
		t.Fatalf("DecideActionItem() = %#v, %v", decided, err)
	}
	if _, err := store.DecideActionItem(t.Context(), decision); err == nil {
		t.Fatal("DecideActionItem() replay error = nil")
	}
	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].ExecutionID != item.ExecutionID {
		t.Fatalf("PendingDecisions() = %#v, %v", pending, err)
	}
	if err := store.MarkDecisionDelivered(t.Context(), item.ID); err != nil {
		t.Fatalf("MarkDecisionDelivered() failed: %v", err)
	}
	pending, err = store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("PendingDecisions() after delivery = %#v, %v", pending, err)
	}
}
