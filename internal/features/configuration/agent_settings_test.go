package configuration

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestAgentTuningSurvivesReloadAndReset(t *testing.T) {
	baseline := agentTuningBaseline()
	store := &memoryStore{overrides: map[string]json.RawMessage{}}

	service, err := New(t.Context(), store, baseline)
	if err != nil {
		t.Fatalf("initialize configuration: %v", err)
	}

	_, err = service.Update(t.Context(), Update{Changes: map[string]json.RawMessage{"agent-profile-1-cpus": json.RawMessage(`"0.5"`), "agent-profile-1-model": json.RawMessage(`"new-model"`), "agent-profile-1-memory": json.RawMessage(`"512m"`)}})
	if err != nil {
		t.Fatalf("save tuning: %v", err)
	}

	reloaded, err := New(t.Context(), store, baseline)
	if err != nil {
		t.Fatalf("reload configuration: %v", err)
	}

	for _, tc := range []struct{ key, want string }{
		{key: "agent-profile-1-cpus", want: "0.5"},
		{key: "agent-profile-1-model", want: "new-model"},
		{key: "agent-profile-1-memory", want: "512m"},
	} {
		if got := reloaded.Effective()[tc.key]; got != tc.want {
			t.Errorf("reloaded %s = %v, want %q", tc.key, got, tc.want)
		}
	}

	_, updateErr2 := reloaded.Update(t.Context(), Update{Revision: 1, Changes: map[string]json.RawMessage{"agent-profile-1-cpus": json.RawMessage(`null`)}})
	if updateErr2 != nil {
		t.Fatalf("clear CPU override: %v", updateErr2)
	}

	if reloaded.Effective()["agent-profile-1-cpus"] != "4" {
		t.Fatal("reset did not restore deployment default")
	}
}

func agentTuningBaseline() map[string]any {
	return map[string]any{
		"agent-profile-1-model":   "original",
		"agent-profile-1-cpus":    "4",
		"agent-profile-1-memory":  "8g",
		"agent-profile-1-pids":    512,
		"agent-profile-1-timeout": 60000000000,
		"agent-profile-1-command": "--run",
		"agent-profile-1-image":   "host@sha256:abc",
		"agent-profile-1-network": "private",
	}
}

func TestAgentTuningCatalog(t *testing.T) {
	service, err := New(t.Context(), &memoryStore{overrides: map[string]json.RawMessage{}}, agentTuningBaseline())
	if err != nil {
		t.Fatalf("initialize tuning catalog: %v", err)
	}

	settings := make(map[string]Setting)
	for _, setting := range service.Snapshot().Settings {
		settings[setting.Key] = setting
	}

	for _, tc := range []struct {
		key          string
		wantEditable bool
		wantType     string
	}{
		{key: "agent-profile-1-model", wantEditable: true, wantType: "string"},
		{key: "agent-profile-1-cpus", wantEditable: true, wantType: "string"},
		{key: "agent-profile-1-memory", wantEditable: true, wantType: "string"},
		{key: "agent-profile-1-pids", wantEditable: true, wantType: "integer"},
		{key: "agent-profile-1-timeout", wantEditable: true, wantType: "duration"},
		{key: "agent-profile-1-command", wantType: "string"},
		{key: "agent-profile-1-image", wantType: "string"},
		{key: "agent-profile-1-network", wantType: "string"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			setting, ok := settings[tc.key]
			if !ok {
				t.Fatalf("catalog missing %s", tc.key)
			}

			if setting.Editable != tc.wantEditable {
				t.Errorf("editable = %v, want %v", setting.Editable, tc.wantEditable)
			}

			if setting.Type != tc.wantType {
				t.Errorf("type = %q, want %q", setting.Type, tc.wantType)
			}

			if setting.Section != "agent" {
				t.Errorf("section = %q, want agent", setting.Section)
			}
		})
	}
}

func TestRejectedTuningUpdatesDoNotPersist(t *testing.T) {
	for _, tc := range []struct {
		name          string
		key           string
		raw           string
		wantErr       error
		wantErrorText string
	}{
		{name: "invalid CPUs", key: "agent-profile-1-cpus", raw: `"NaN"`, wantErrorText: "agent-profile-1-cpus: CPUs must be a positive number, for example 0.5 or 4"},
		{name: "invalid memory", key: "agent-profile-1-memory", raw: `"0"`, wantErrorText: "agent-profile-1-memory: memory must be at least 6m and fit within a signed 64-bit byte count"},
		{name: "empty model", key: "agent-profile-1-model", raw: `""`, wantErr: errEmptySetting},
		{name: "zero processes", key: "agent-profile-1-pids", raw: `0`, wantErr: errInvalidIntegerSetting},
		{name: "negative timeout", key: "agent-profile-1-timeout", raw: `-1`, wantErr: errInvalidIntegerSetting},
		{name: "locked command", key: "agent-profile-1-command", raw: `"anything"`, wantErr: errImmutableSetting},
		{name: "locked image", key: "agent-profile-1-image", raw: `"image"`, wantErr: errImmutableSetting},
		{name: "locked network", key: "agent-profile-1-network", raw: `"host"`, wantErr: errImmutableSetting},
		{name: "absent profile", key: "agent-profile-99-model", raw: `"absent"`, wantErr: errImmutableSetting},
		{name: "fractional processes", key: "agent-profile-1-pids", raw: `1.5`, wantErr: errInvalidIntegerSetting},
		{name: "string processes", key: "agent-profile-1-pids", raw: `"32"`, wantErr: errInvalidIntegerSetting},
		{name: "malformed JSON", key: "agent-profile-1-model", raw: `"unterminated`, wantErr: errEmptySetting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseline := agentTuningBaseline()
			store := &memoryStore{overrides: map[string]json.RawMessage{}}

			service, err := New(t.Context(), store, baseline)
			if err != nil {
				t.Fatalf("initialize tuning validation: %v", err)
			}

			_, err = service.Update(t.Context(), Update{Changes: map[string]json.RawMessage{tc.key: json.RawMessage(tc.raw)}})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("update error = %v, want %v", err, tc.wantErr)
				}
			} else if err == nil || err.Error() != tc.wantErrorText {
				t.Errorf("update error = %v, want %q", err, tc.wantErrorText)
			}

			if store.revision != 0 {
				t.Errorf("persisted revision = %d, want zero", store.revision)
			}

			if len(store.overrides) != 0 {
				t.Errorf("persisted overrides = %v, want empty", store.overrides)
			}

			if service.Snapshot().Revision != 0 {
				t.Errorf("published revision = %d, want zero", service.Snapshot().Revision)
			}

			if got := service.Effective()[tc.key]; got != baseline[tc.key] {
				t.Errorf("effective %s = %v, want baseline %v", tc.key, got, baseline[tc.key])
			}
		})
	}
}
