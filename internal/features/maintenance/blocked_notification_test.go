package maintenance

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestCreateBlockedNotificationRequiresAcknowledgementOnly(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close blocked notification store: %v", err)
		}
	})

	service := &Service{store: store}
	input := findingInput{Finding: harness.Finding{ID: "finding-1", Repository: "snapcrafters/sublime-text"}}
	old := harness.ActionItem{
		ID: "review:old", Kind: "classification-review", Repository: input.Finding.Repository,
		FindingID: input.Finding.ID, ExecutionID: "finding:old", Title: "Classify failure", Summary: "Unknown",
		State: harness.ActionPending, BindingHash: "old-binding", Nonce: "old-nonce",
	}

	createActionItemErr := store.CreateActionItem(t.Context(), old)
	if createActionItemErr != nil {
		t.Fatalf("CreateActionItem(old) failed: %v", createActionItemErr)
	}

	classification := harness.Classification{
		ID: "classification-1", FindingID: input.Finding.ID,
		Repository: input.Finding.Repository, ClassifierID: "unsupported-snapcraft-base", Disposition: harness.Blocked,
		Confidence: 1, Summary: "The build service needs a newer Snapcraft.", Authoritative: true,
	}

	item, err := service.createBlockedNotification(t.Context(), "finding:finding-1", input, classification)
	if err != nil {
		t.Fatalf("createBlockedNotification() failed: %v", err)
	}

	if item.Kind != "blocked-failure" || item.ExecutionID != "finding:finding-1" || item.State != harness.ActionPending {
		t.Fatalf("createBlockedNotification() = %#v, want pending acknowledgement bound to workflow", item)
	}

	actions, err := store.ActionItems(t.Context(), "", 10)
	if err != nil || len(actions) != 2 {
		t.Fatalf("ActionItems() = %#v, %v, want old and replacement actions", actions, err)
	}

	for _, action := range actions {
		if action.ID == old.ID && action.State != harness.ActionInvalidated {
			t.Fatalf("superseded action state = %q, want invalidated", action.State)
		}
	}

	decision := harness.Decision{
		ActionID: item.ID, Nonce: item.Nonce, BindingHash: item.BindingHash,
		State: harness.ActionAcknowledged, Actor: "jon@example.com",
	}

	decided, err := store.DecideActionItem(t.Context(), decision)
	if err != nil || decided.State != harness.ActionAcknowledged {
		t.Fatalf("DecideActionItem() = %#v, %v, want acknowledged", decided, err)
	}

	pending, err := store.PendingDecisions(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].ActionID != old.ID {
		t.Fatalf("PendingDecisions() = %#v, %v, want dismissal for superseded workflow only", pending, err)
	}
}
