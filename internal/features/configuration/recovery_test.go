package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var (
	errRollbackStorageUnavailable = errors.New("rollback storage unavailable")
	errApplyInterrupted           = errors.New("apply interrupted")
	errInitialApplicationFailed   = errors.New("initial application failed")
	errRuntimeRestorationFailed   = errors.New("runtime restoration failed")
)

type recoveringStore struct {
	memoryStore
	writes       int
	failRollback bool
}

func (s *recoveringStore) UpdateConfigurationOverrides(ctx context.Context, revision int64, changes map[string]json.RawMessage) (int64, error) {
	errErr := ctx.Err()
	if errErr != nil {
		return 0, errErr
	}

	s.writes++
	if s.failRollback && s.writes == 2 {
		return 0, errRollbackStorageUnavailable
	}

	return s.memoryStore.UpdateConfigurationOverrides(ctx, revision, changes)
}

func TestCancelledUpdateStillRestoresRuntimeAndPersistence(t *testing.T) {
	store := &recoveringStore{memoryStore: memoryStore{overrides: map[string]json.RawMessage{}}}

	s, err := New(t.Context(), store, map[string]any{"write-actions": false})
	if err != nil {
		t.Fatalf("create settings: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	calls := 0
	runtimeWrites := false

	s.SetApplier(func(ctx context.Context, values map[string]any) error {
		calls++

		errErr := ctx.Err()
		if errErr != nil {
			return errErr
		}

		runtimeWrites = values["write-actions"].(bool)

		if calls == 1 {
			cancel()

			return errApplyInterrupted
		}

		return nil
	})

	_, err = s.Update(ctx, Update{Changes: map[string]json.RawMessage{"write-actions": json.RawMessage("true")}, ConfirmWriteActions: true})
	if err == nil || !strings.Contains(err.Error(), "apply interrupted") {
		t.Fatalf("update error = %v, want application failure", err)
	}

	if calls != 2 || runtimeWrites || len(store.overrides) != 0 || s.Snapshot().RecoveryError != "" {
		t.Fatalf("compensation calls=%d writes=%t overrides=%v snapshot=%+v", calls, runtimeWrites, store.overrides, s.Snapshot())
	}
}

func TestFailedCompensationDisablesWritesAndFaultsSettings(t *testing.T) {
	for _, storageFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "runtime rollback", true: "storage rollback"}[storageFailure], func(t *testing.T) {
			store := &recoveringStore{memoryStore: memoryStore{overrides: map[string]json.RawMessage{}}, failRollback: storageFailure}

			s, err := New(t.Context(), store, map[string]any{"write-actions": false})
			if err != nil {
				t.Fatalf("create settings: %v", err)
			}

			calls := 0

			s.SetApplier(func(context.Context, map[string]any) error {
				calls++
				if calls == 1 {
					return errInitialApplicationFailed
				}

				if !storageFailure {
					return errRuntimeRestorationFailed
				}

				return nil
			})

			closed := false

			s.SetRecoveryFailureHandler(func() { closed = true })

			_, err = s.Update(t.Context(), Update{Changes: map[string]json.RawMessage{"write-actions": json.RawMessage("true")}, ConfirmWriteActions: true})
			if err == nil || !strings.Contains(err.Error(), "restore") || !closed || calls != 2 {
				t.Fatalf("failed compensation error=%v closed=%t apply calls=%d", err, closed, calls)
			}

			if string(store.overrides["write-actions"]) != "false" || s.Effective()["write-actions"] != false || s.Snapshot().RecoveryError == "" {
				t.Fatalf("unsafe recovery overrides=%v snapshot=%+v", store.overrides, s.Snapshot())
			}

			_, updateErr := s.Update(t.Context(), Update{Revision: s.Snapshot().Revision})
			if updateErr == nil {
				t.Fatal("faulted settings accepted another update")
			}
		})
	}
}

func TestUpdateAndReadUseSameSnapshotProjection(t *testing.T) {
	s, err := New(t.Context(), &memoryStore{overrides: map[string]json.RawMessage{}}, map[string]any{"notification-user": "before"})
	if err != nil {
		t.Fatalf("create settings: %v", err)
	}

	updated, err := s.Update(t.Context(), Update{Changes: map[string]json.RawMessage{"notification-user": json.RawMessage(`"after"`)}})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}

	left, err := json.Marshal(updated)
	if err != nil {
		t.Fatalf("encode update snapshot: %v", err)
	}

	right, err := json.Marshal(s.Snapshot())
	if err != nil {
		t.Fatalf("encode read snapshot: %v", err)
	}

	if string(left) != string(right) {
		t.Fatalf("update=%s read=%s", left, right)
	}
}

func TestSnapshotAndEffectiveDoNotExposeMutableConfiguration(t *testing.T) {
	baseline := map[string]any{"dashboard-trusted-proxies": []string{"127.0.0.1/32"}}

	s, err := New(t.Context(), &memoryStore{overrides: map[string]json.RawMessage{}}, baseline)
	if err != nil {
		t.Fatalf("create settings: %v", err)
	}

	baseline["dashboard-trusted-proxies"].([]string)[0] = "0.0.0.0/0"
	s.Effective()["dashboard-trusted-proxies"].([]string)[0] = "0.0.0.0/0"
	s.Snapshot().Settings[0].Baseline.([]string)[0] = "0.0.0.0/0"

	s.Snapshot().Settings[0].Effective.([]string)[0] = "0.0.0.0/0"
	if got := s.Effective()["dashboard-trusted-proxies"].([]string)[0]; got != "127.0.0.1/32" {
		t.Fatalf("external mutation changed configuration: %q", got)
	}
}
