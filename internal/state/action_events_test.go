package state

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAppendActionEventIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	event := actionEventFixtures()[0]

	first, err := store.AppendActionEvent(t.Context(), event)
	if err != nil {
		t.Fatalf("AppendActionEvent(first) failed: %v", err)
	}

	duplicate, err := store.AppendActionEvent(t.Context(), event)
	if err != nil {
		t.Fatalf("AppendActionEvent(duplicate) failed: %v", err)
	}

	if first != 1 {
		t.Errorf("first ID = %d, want 1", first)
	}

	if duplicate != first {
		t.Errorf("duplicate ID = %d, want original ID %d", duplicate, first)
	}

	page, err := store.ActionEvents(t.Context(), ActionEventQuery{})
	if err != nil {
		t.Fatalf("ActionEvents() failed: %v", err)
	}

	if len(page.Events) != 1 {
		t.Errorf("event count after duplicate = %d, want 1", len(page.Events))
	}
}

func TestActionEventQueries(t *testing.T) {
	store := newTestStore(t)
	for _, event := range actionEventFixtures() {
		_, err := store.AppendActionEvent(t.Context(), event)
		if err != nil {
			t.Fatalf("AppendActionEvent(%s) failed: %v", event.EventKey, err)
		}
	}

	boundary := time.Date(2026, time.September, 2, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		query        ActionEventQuery
		wantKeys     []string
		wantPage     int
		wantSize     int
		wantNext     bool
		wantPrevious bool
	}{
		{
			name:     "defaults",
			wantKeys: []string{"push:1", "approve:1", "comment:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "first page",
			query:    ActionEventQuery{Page: 1, PageSize: 2},
			wantKeys: []string{"push:1", "approve:1"},
			wantPage: 1,
			wantSize: 2,
			wantNext: true,
		},
		{
			name:         "second page",
			query:        ActionEventQuery{Page: 2, PageSize: 2},
			wantKeys:     []string{"comment:1"},
			wantPage:     2,
			wantSize:     2,
			wantPrevious: true,
		},
		{
			name:         "empty page",
			query:        ActionEventQuery{Page: 3, PageSize: 2},
			wantPage:     3,
			wantSize:     2,
			wantPrevious: true,
		},
		{
			name:     "repository",
			query:    ActionEventQuery{Repository: "snapcrafters/beta"},
			wantKeys: []string{"push:1", "approve:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "action",
			query:    ActionEventQuery{Action: "commented"},
			wantKeys: []string{"comment:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "actor",
			query:    ActionEventQuery{Actor: "Snapforge"},
			wantKeys: []string{"push:1", "comment:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "inclusive lower bound",
			query:    ActionEventQuery{From: boundary},
			wantKeys: []string{"push:1", "approve:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "inclusive upper bound",
			query:    ActionEventQuery{To: boundary},
			wantKeys: []string{"approve:1", "comment:1"},
			wantPage: 1,
			wantSize: 25,
		},
		{
			name:     "combined filters",
			query:    ActionEventQuery{Repository: "snapcrafters/beta", Actor: "Snapforge", From: boundary},
			wantKeys: []string{"push:1"},
			wantPage: 1,
			wantSize: 25,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.ActionEvents(t.Context(), tc.query)
			if err != nil {
				t.Fatalf("ActionEvents() failed: %v", err)
			}

			keys := make([]string, len(got.Events))
			for i, event := range got.Events {
				keys[i] = event.EventKey
			}

			if !slices.Equal(keys, tc.wantKeys) {
				t.Errorf("event keys = %q, want %q", keys, tc.wantKeys)
			}

			if got.Page != tc.wantPage {
				t.Errorf("Page = %d, want %d", got.Page, tc.wantPage)
			}

			if got.PageSize != tc.wantSize {
				t.Errorf("PageSize = %d, want %d", got.PageSize, tc.wantSize)
			}

			if got.HasNext != tc.wantNext {
				t.Errorf("HasNext = %v, want %v", got.HasNext, tc.wantNext)
			}

			if got.HasPrevious != tc.wantPrevious {
				t.Errorf("HasPrevious = %v, want %v", got.HasPrevious, tc.wantPrevious)
			}

			if !slices.Equal(got.Facets.Repositories, []string{"snapcrafters/alpha", "snapcrafters/beta"}) {
				t.Errorf("repository facets = %q, want alpha/beta", got.Facets.Repositories)
			}

			if !slices.Equal(got.Facets.Actions, []string{"approved-remediation", "commented", "pushed-branch"}) {
				t.Errorf("action facets = %q, want approved/commented/pushed", got.Facets.Actions)
			}

			if !slices.Equal(got.Facets.Actors, []string{"Snapforge", "jon@example.com"}) {
				t.Errorf("actor facets = %q, want Snapforge/operator", got.Facets.Actors)
			}
		})
	}
}

func TestAppendActionEventValidatesRequiredIdentity(t *testing.T) {
	valid := actionEventFixtures()[0]
	missingKey := valid
	missingAction := valid
	missingActor := valid
	missingExecution := valid
	invalidActor := valid
	missingKey.EventKey = ""
	missingAction.Action = ""
	missingActor.ActorIdentity = ""
	missingExecution.ExecutionID = ""
	invalidActor.ActorType = "unknown"
	whitespaceKey := valid
	whitespaceAction := valid
	whitespaceActor := valid
	whitespaceExecution := valid
	whitespaceKey.EventKey = " \t"
	whitespaceAction.Action = " \t"
	whitespaceActor.ActorIdentity = " \t"
	whitespaceExecution.ExecutionID = " \t"

	tests := []struct {
		name      string
		event     ActionEvent
		wantError error
	}{
		{name: "missing key", event: missingKey, wantError: errIncompleteActionEvent},
		{name: "missing action", event: missingAction, wantError: errIncompleteActionEvent},
		{name: "missing actor", event: missingActor, wantError: errIncompleteActionEvent},
		{name: "missing execution", event: missingExecution, wantError: errIncompleteActionEvent},
		{name: "whitespace key", event: whitespaceKey, wantError: errIncompleteActionEvent},
		{name: "whitespace action", event: whitespaceAction, wantError: errIncompleteActionEvent},
		{name: "whitespace actor", event: whitespaceActor, wantError: errIncompleteActionEvent},
		{name: "whitespace execution", event: whitespaceExecution, wantError: errIncompleteActionEvent},
		{name: "invalid actor type", event: invalidActor, wantError: errInvalidActorType},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)

			id, err := store.AppendActionEvent(t.Context(), tc.event)
			if !errors.Is(err, tc.wantError) {
				t.Errorf("AppendActionEvent() error = %v, want %v", err, tc.wantError)
			}

			if id != 0 {
				t.Errorf("ID = %d, want zero on validation failure", id)
			}
		})
	}
}

func actionEventFixtures() []ActionEvent {
	return []ActionEvent{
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
}
