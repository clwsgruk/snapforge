package configuration

import (
	"encoding/json"
	"testing"
)

func TestAgentTuningCatalogAndValidation(t *testing.T) {
	baseline := map[string]any{
		"agent-profile-1-model": "original", "agent-profile-1-cpus": "4", "agent-profile-1-memory": "8g", "agent-profile-1-pids": 512, "agent-profile-1-timeout": 60000000000,
		"agent-profile-1-command": "--run", "agent-profile-1-image": "host@sha256:abc", "agent-profile-1-network": "private",
	}
	store := &memoryStore{overrides: map[string]json.RawMessage{}}

	service, err := New(t.Context(), store, baseline)
	if err != nil {
		t.Fatalf("initialize configuration: %v", err)
	}

	for _, item := range service.Snapshot().Settings {
		want := item.Key != "agent-profile-1-command" && item.Key != "agent-profile-1-image" && item.Key != "agent-profile-1-network"
		if item.Editable != want {
			t.Errorf("%s editable = %v", item.Key, item.Editable)
		}
	}

	for key, raw := range map[string]string{"agent-profile-1-cpus": `"NaN"`, "agent-profile-1-memory": `"0"`, "agent-profile-1-model": `""`, "agent-profile-1-pids": `0`, "agent-profile-1-timeout": `-1`, "agent-profile-1-command": `"anything"`, "agent-profile-1-image": `"image"`, "agent-profile-1-network": `"host"`, "agent-profile-99-model": `"absent"`} {
		_, updateErr := service.Update(t.Context(), Update{Changes: map[string]json.RawMessage{key: json.RawMessage(raw)}})
		if updateErr == nil {
			t.Errorf("accepted %s=%s", key, raw)
		}
	}

	if store.revision != 0 {
		t.Fatal("invalid settings were persisted")
	}

	_, err = service.Update(t.Context(), Update{Changes: map[string]json.RawMessage{"agent-profile-1-cpus": json.RawMessage(`"0.5"`), "agent-profile-1-model": json.RawMessage(`"new-model"`), "agent-profile-1-memory": json.RawMessage(`"512m"`)}})
	if err != nil {
		t.Fatalf("save tuning: %v", err)
	}

	reloaded, err := New(t.Context(), store, baseline)
	if err != nil {
		t.Fatalf("reload configuration: %v", err)
	}

	if reloaded.Effective()["agent-profile-1-cpus"] != "0.5" {
		t.Fatal("tuning did not survive reload")
	}

	_, updateErr2 := reloaded.Update(t.Context(), Update{Revision: 1, Changes: map[string]json.RawMessage{"agent-profile-1-cpus": json.RawMessage(`null`)}})
	if updateErr2 != nil {
		t.Fatalf("clear CPU override: %v", updateErr2)
	}

	if reloaded.Effective()["agent-profile-1-cpus"] != "4" {
		t.Fatal("reset did not restore deployment default")
	}
}
