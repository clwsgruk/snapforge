package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type memoryStore struct {
	revision  int64
	overrides map[string]json.RawMessage
}

func (s *memoryStore) ConfigurationOverrides(context.Context) (int64, map[string]json.RawMessage, error) {
	return s.revision, cloneRaw(s.overrides), nil
}

func (s *memoryStore) UpdateConfigurationOverrides(_ context.Context, expected int64, changes map[string]json.RawMessage) (int64, error) {
	if expected != s.revision {
		return 0, ErrConflict
	}

	for key, value := range changes {
		if string(value) == "null" {
			delete(s.overrides, key)
		} else {
			s.overrides[key] = append(json.RawMessage(nil), value...)
		}
	}

	s.revision++

	return s.revision, nil
}

func TestServiceUsesBaselineUntilExplicitlyOverridden(t *testing.T) {
	store := &memoryStore{overrides: map[string]json.RawMessage{}}

	service, err := New(t.Context(), store, map[string]any{"scheduler-enabled": true, "state-dir": "/state"})
	if err != nil {
		t.Fatalf("create configuration service: %v", err)
	}

	snapshot := service.Snapshot()
	if snapshot.Revision != 0 || len(snapshot.Settings) != 2 {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	if snapshot.Settings[0].Key != "scheduler-enabled" || snapshot.Settings[0].Effective != true {
		t.Fatalf("baseline setting = %+v", snapshot.Settings[0])
	}

	if snapshot.Settings[1].Editable {
		t.Fatalf("deployment setting should be locked: %+v", snapshot.Settings[1])
	}
}

func TestServiceAppliesAndClearsOverride(t *testing.T) {
	store := &memoryStore{overrides: map[string]json.RawMessage{}}

	service, err := New(t.Context(), store, map[string]any{"notification-user": "baseline"})
	if err != nil {
		t.Fatalf("create configuration service: %v", err)
	}

	applied := ""

	service.SetApplier(func(_ context.Context, values map[string]any) error {
		applied, _ = values["notification-user"].(string)

		return nil
	})

	snapshot, err := service.Update(t.Context(), Update{Revision: 0, Changes: map[string]json.RawMessage{"notification-user": json.RawMessage(`"operator"`)}})
	if err != nil {
		t.Fatalf("save override: %v", err)
	}

	if snapshot.Revision != 1 || applied != "operator" || snapshot.Settings[0].Override != "operator" {
		t.Fatalf("applied snapshot = %+v, value = %q", snapshot, applied)
	}

	snapshot, err = service.Update(t.Context(), Update{Revision: 1, Changes: map[string]json.RawMessage{"notification-user": json.RawMessage("null")}})
	if err != nil {
		t.Fatalf("clear override: %v", err)
	}

	if snapshot.Revision != 2 || applied != "baseline" || snapshot.Settings[0].Override != nil {
		t.Fatalf("cleared snapshot = %+v, value = %q", snapshot, applied)
	}
}

func TestServiceGuardsWritesAndRevision(t *testing.T) {
	service, err := New(t.Context(), &memoryStore{overrides: map[string]json.RawMessage{}}, map[string]any{"write-actions": false})
	if err != nil {
		t.Fatalf("create configuration service: %v", err)
	}

	change := map[string]json.RawMessage{"write-actions": json.RawMessage("true")}

	_, updateErr := service.Update(t.Context(), Update{Revision: 0, Changes: change})
	if updateErr == nil {
		t.Fatal("write actions should require confirmation")
	}

	_, updateErr2 := service.Update(t.Context(), Update{Revision: 1, Changes: change, ConfirmWriteActions: true})
	if !errors.Is(updateErr2, ErrConflict) {
		t.Fatalf("stale update error = %v, want conflict", updateErr2)
	}
}
