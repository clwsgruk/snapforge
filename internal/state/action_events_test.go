package state

import (
	"testing"
	"time"
)

func TestActionEventsAreIdempotentFilteredAndPaginated(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	events := []ActionEvent{
		{
			EventKey: "comment:1", OccurredAt: "2026-09-01T10:00:00Z", Action: "commented", ActorType: ActionActorSnapforge,
			ActorIdentity: "Snapforge", ExecutionID: "notify:1", Repository: "snapcrafters/alpha", ExternalURL: "https://github.com/snapcrafters/alpha/issues/1",
		},
		{
			EventKey: "approve:1", OccurredAt: "2026-09-02T10:00:00Z", Action: "approved-remediation", ActorType: ActionActorOperator,
			ActorIdentity: "jon@example.com", ExecutionID: "remediate:1", Repository: "snapcrafters/beta",
		},
		{
			EventKey: "push:1", OccurredAt: "2026-09-03T10:00:00Z", Action: "pushed-branch", ActorType: ActionActorSnapforge,
			ActorIdentity: "Snapforge", ExecutionID: "remediate:1", Repository: "snapcrafters/beta", Branch: "maintenance/finding-1",
		},
	}
	for _, event := range events {
		_, appendActionEventErr := store.AppendActionEvent(t.Context(), event)
		if appendActionEventErr != nil {
			t.Fatalf("AppendActionEvent(%s) failed: %v", event.EventKey, appendActionEventErr)
		}
	}

	firstID, err := store.AppendActionEvent(t.Context(), events[0])
	if err != nil || firstID != 1 {
		t.Fatalf("duplicate AppendActionEvent() = %d, %v, want original ID 1", firstID, err)
	}

	page, err := store.ActionEvents(t.Context(), ActionEventQuery{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("ActionEvents() failed: %v", err)
	}

	if len(page.Events) != 2 || page.Events[0].EventKey != "push:1" || !page.HasNext || page.HasPrevious {
		t.Fatalf("first page = %#v", page)
	}

	if len(page.Facets.Repositories) != 2 || len(page.Facets.Actions) != 3 || len(page.Facets.Actors) != 2 {
		t.Fatalf("facets = %#v", page.Facets)
	}

	from := time.Date(2026, time.September, 2, 0, 0, 0, 0, time.UTC)

	filtered, err := store.ActionEvents(t.Context(), ActionEventQuery{
		Repository: "snapcrafters/beta", Actor: "Snapforge", From: from,
	})
	if err != nil {
		t.Fatalf("filtered ActionEvents() failed: %v", err)
	}

	if len(filtered.Events) != 1 || filtered.Events[0].Action != "pushed-branch" {
		t.Fatalf("filtered events = %#v", filtered.Events)
	}
}

func TestAppendActionEventValidatesRequiredIdentity(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	_, appendActionEventErr := store.AppendActionEvent(t.Context(), ActionEvent{ActorType: ActionActorSnapforge})
	if appendActionEventErr == nil {
		t.Fatal("AppendActionEvent() error = nil, want validation error")
	}
}
