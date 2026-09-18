package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/features/configuration"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestProfileOptionsResolveSavedChangesAndDefaultsPerDispatch(t *testing.T) {
	baseline, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}

	baseline.AgentProfiles = []agent.Profile{
		{Name: "codex", CPUs: "4", Memory: "8g", PIDs: 512, Timeout: time.Hour, Environment: map[string]string{"CODEX_MODEL": "original"}},
		{Name: "other", CPUs: "2", Memory: "4g", PIDs: 128, Timeout: time.Minute},
	}

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})

	service, err := configuration.New(t.Context(), store, baseline.configuration())
	if err != nil {
		t.Fatalf("initialize configuration: %v", err)
	}

	service.SetApplier(func(_ context.Context, values map[string]any) error {
		_, err := baseline.withConfiguration(values)

		return err
	})
	resolve := profileOptions(baseline, service)

	before, err := resolve("codex")
	if err != nil {
		t.Fatalf("resolve baseline: %v", err)
	}

	_, err = service.Update(t.Context(), configuration.Update{Changes: map[string]json.RawMessage{
		"agent-profile-1-model": json.RawMessage(`"new-model"`), "agent-profile-1-cpus": json.RawMessage(`"0.5"`),
		"agent-profile-1-memory": json.RawMessage(`"512m"`), "agent-profile-1-pids": json.RawMessage(`128`), "agent-profile-1-timeout": json.RawMessage(`120000000000`),
	}})
	if err != nil {
		t.Fatalf("save agent tuning: %v", err)
	}

	after, err := resolve("codex")
	if err != nil {
		t.Fatalf("resolve saved tuning: %v", err)
	}

	if *after.Model != "new-model" || after.CPUs != "0.5" || after.Memory != "512m" || after.PIDs != 128 || after.Timeout != 2*time.Minute {
		t.Fatalf("effective options = %+v", after)
	}

	if *before.Model != "original" || baseline.AgentProfiles[0].Environment["CODEX_MODEL"] != "original" {
		t.Fatal("saved change mutated an earlier snapshot or deployment baseline")
	}

	other, err := resolve("other")
	if err != nil || other.CPUs != "2" || other.Model != nil {
		t.Fatalf("other profile changed: %+v, %v", other, err)
	}

	reloaded, err := configuration.New(t.Context(), store, baseline.configuration())
	if err != nil {
		t.Fatalf("reload configuration: %v", err)
	}

	resumed, err := profileOptions(baseline, reloaded)("codex")
	if err != nil || resumed.CPUs != "0.5" {
		t.Fatalf("reloaded tuning = %+v, %v", resumed, err)
	}

	_, err = service.Update(t.Context(), configuration.Update{Revision: 1, Changes: map[string]json.RawMessage{"agent-profile-1-model": json.RawMessage(`null`), "agent-profile-1-cpus": json.RawMessage(`null`)}})
	if err != nil {
		t.Fatalf("clear overrides: %v", err)
	}

	reset, err := resolve("codex")
	if err != nil || reset.CPUs != "4" || *reset.Model != "original" {
		t.Fatalf("reset tuning = %+v, %v", reset, err)
	}

	_, resolveErr := resolve("missing")
	if resolveErr == nil {
		t.Fatal("unknown profile was accepted")
	}
}
