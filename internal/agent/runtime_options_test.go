package agent

import (
	"slices"
	"testing"
	"time"
)

func TestRuntimeOptionsPreserveHostIsolationAndDoNotMutateProfile(t *testing.T) {
	profile := Profile{
		Name: "codex", Image: "host/image@sha256:abc", Command: []string{"--run"},
		Capabilities: []Purpose{Classify}, Network: "private", Credentials: []CredentialMount{{Source: "/auth", Target: "/run/auth"}},
		Environment: map[string]string{"CODEX_MODEL": "original", "OTHER": "unchanged"}, CPUs: "4", Memory: "8g", PIDs: 512, Timeout: time.Hour,
	}
	options := profile.Options()
	model := "new-model"
	options.Model, options.CPUs, options.Memory, options.PIDs, options.Timeout = &model, "0.5", "512m", 128, time.Minute

	updated, err := options.Apply(profile)
	if err != nil {
		t.Fatalf("apply runtime tuning: %v", err)
	}

	if updated.CPUs != options.CPUs || updated.Memory != options.Memory || updated.PIDs != options.PIDs || updated.Timeout != options.Timeout || updated.Environment["CODEX_MODEL"] != model {
		t.Fatalf("options = %+v, want %+v", updated.Options(), options)
	}

	if updated.Image != profile.Image || updated.Name != profile.Name || updated.Network != profile.Network ||
		!slices.Equal(updated.Command, profile.Command) || !slices.Equal(updated.Credentials, profile.Credentials) || !slices.Equal(updated.Capabilities, profile.Capabilities) {
		t.Fatal("runtime tuning changed the host execution boundary")
	}

	if profile.Environment["CODEX_MODEL"] != "original" || profile.CPUs != "4" || updated.Environment["OTHER"] != "unchanged" {
		t.Fatal("profile was mutated")
	}
}

func TestRuntimeOptionsValidation(t *testing.T) {
	for _, value := range []string{"0", "-1", "NaN", "Inf", "1e999", "", "--privileged"} {
		validateCPUsErr := ValidateCPUs(value)
		if validateCPUsErr == nil {
			t.Errorf("accepted invalid CPUs %q", value)
		}
	}

	for _, value := range []string{"0.5", "4", "1.25"} {
		validateCPUsErr2 := ValidateCPUs(value)
		if validateCPUsErr2 != nil {
			t.Errorf("CPUs %q: %v", value, validateCPUsErr2)
		}
	}

	for _, value := range []string{"0", "-1g", "5m", "unlimited", "1.5g", "999999999999999999999g", "8589934592g"} {
		validateMemoryErr := ValidateMemory(value)
		if validateMemoryErr == nil {
			t.Errorf("accepted invalid memory %q", value)
		}
	}

	for _, value := range []string{"6m", "8G", "512m", "6291456", "6144k"} {
		validateMemoryErr2 := ValidateMemory(value)
		if validateMemoryErr2 != nil {
			t.Errorf("memory %q: %v", value, validateMemoryErr2)
		}
	}

	for _, value := range []string{"", "  ", "model\nother", "model\x00"} {
		validateModelErr := ValidateModel(value)
		if validateModelErr == nil {
			t.Errorf("accepted invalid model %q", value)
		}
	}
}
