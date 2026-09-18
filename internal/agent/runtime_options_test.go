package agent

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRuntimeOptionsPreserveHostIsolationAndDoNotMutateProfile(t *testing.T) {
	profile := Profile{
		Name:         "codex",
		Image:        "host/image@sha256:abc",
		Command:      []string{"--run"},
		Capabilities: []Purpose{Classify},
		Network:      "private",
		Credentials:  []CredentialMount{{Source: "/auth", Target: "/run/auth"}},
		Environment:  map[string]string{"CODEX_MODEL": "original", "OTHER": "unchanged"},
		CPUs:         "4",
		Memory:       "8g",
		PIDs:         512,
		Timeout:      time.Hour,
	}

	options := profile.Options()
	model := "new-model"
	options.Model = &model
	options.CPUs = "0.5"
	options.Memory = "512m"
	options.PIDs = 128
	options.Timeout = time.Minute

	updated, err := options.Apply(profile)
	if err != nil {
		t.Fatalf("apply runtime tuning: %v", err)
	}

	for _, test := range []struct{ name, got, want string }{
		{name: "CPUs", got: updated.CPUs, want: options.CPUs},
		{name: "memory", got: updated.Memory, want: options.Memory},
		{name: "model", got: updated.Environment["CODEX_MODEL"], want: model},
		{name: "image", got: updated.Image, want: profile.Image},
		{name: "name", got: updated.Name, want: profile.Name},
		{name: "network", got: updated.Network, want: profile.Network},
		{name: "original model", got: profile.Environment["CODEX_MODEL"], want: "original"},
		{name: "original CPUs", got: profile.CPUs, want: "4"},
		{name: "other environment", got: updated.Environment["OTHER"], want: "unchanged"},
	} {
		if test.got != test.want {
			t.Errorf("%s = %q, want %q", test.name, test.got, test.want)
		}
	}

	if updated.PIDs != options.PIDs {
		t.Errorf("PIDs = %d, want %d", updated.PIDs, options.PIDs)
	}

	if updated.Timeout != options.Timeout {
		t.Errorf("timeout = %v, want %v", updated.Timeout, options.Timeout)
	}

	if !slices.Equal(updated.Command, profile.Command) {
		t.Errorf("command = %v, want %v", updated.Command, profile.Command)
	}

	if !slices.Equal(updated.Credentials, profile.Credentials) {
		t.Errorf("credentials = %v, want %v", updated.Credentials, profile.Credentials)
	}

	if !slices.Equal(updated.Capabilities, profile.Capabilities) {
		t.Errorf("capabilities = %v, want %v", updated.Capabilities, profile.Capabilities)
	}
}

func TestValidateCPUs(t *testing.T) {
	tests := []struct {
		name, value string
		wantErr     error
	}{
		{name: "zero", value: "0", wantErr: errInvalidCPUs},
		{name: "negative", value: "-1", wantErr: errInvalidCPUs},
		{name: "not a number", value: "NaN", wantErr: errInvalidCPUs},
		{name: "infinity", value: "Inf", wantErr: errInvalidCPUs},
		{name: "overflow", value: "1e999", wantErr: errInvalidCPUs},
		{name: "empty", value: "", wantErr: errInvalidCPUs},
		{name: "option injection", value: "--privileged", wantErr: errInvalidCPUs},
		{name: "fraction", value: "0.5"},
		{name: "whole", value: "4"},
		{name: "decimal", value: "1.25"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateCPUs(test.value)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("ValidateCPUs(%q) = %v, want %v", test.value, err, test.wantErr)
			}
		})
	}
}

func TestValidateMemory(t *testing.T) {
	tests := []struct {
		name, value string
		wantErr     error
	}{
		{name: "zero", value: "0", wantErr: errInvalidMemoryRange},
		{name: "negative", value: "-1g", wantErr: errInvalidMemoryFormat},
		{name: "below minimum suffix", value: "5m", wantErr: errInvalidMemoryRange},
		{name: "unlimited", value: "unlimited", wantErr: errInvalidMemoryFormat},
		{name: "fractional suffix", value: "1.5g", wantErr: errInvalidMemoryFormat},
		{name: "integer overflow", value: "999999999999999999999g", wantErr: errInvalidMemoryRange},
		{name: "shift overflow", value: "8589934592g", wantErr: errInvalidMemoryRange},
		{name: "below minimum byte", value: "6291455", wantErr: errInvalidMemoryRange},
		{name: "minimum suffix", value: "6m"},
		{name: "uppercase suffix", value: "8G"},
		{name: "megabytes", value: "512m"},
		{name: "minimum bytes", value: "6291456"},
		{name: "minimum kilobytes", value: "6144k"},
		{name: "maximum bytes", value: "9223372036854775807"},
		{name: "above maximum bytes", value: "9223372036854775808", wantErr: errInvalidMemoryRange},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateMemory(test.value)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("ValidateMemory(%q) = %v, want %v", test.value, err, test.wantErr)
			}
		})
	}
}

func TestValidateModel(t *testing.T) {
	tests := []struct {
		name, value string
		wantErr     error
	}{
		{name: "empty", value: "", wantErr: errInvalidModel},
		{name: "spaces", value: "  ", wantErr: errInvalidModel},
		{name: "newline", value: "model\nother", wantErr: errInvalidModel},
		{name: "null", value: "model\x00", wantErr: errInvalidModel},
		{name: "carriage return", value: "model\rother", wantErr: errInvalidModel},
		{name: "identifier", value: "model"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateModel(test.value)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("ValidateModel(%q) = %v, want %v", test.value, err, test.wantErr)
			}
		})
	}
}

func TestRuntimeOptionsValidateAndApply(t *testing.T) {
	model := "model"
	invalidModel := ""

	tests := []struct {
		name    string
		pids    int
		timeout time.Duration
		model   *string
		wantErr error
	}{
		{name: "no model override", pids: 32, timeout: time.Minute},
		{name: "model override", pids: 32, timeout: time.Minute, model: &model},
		{name: "zero processes", timeout: time.Minute, wantErr: errInvalidProcessLimits},
		{name: "negative processes", pids: -1, timeout: time.Minute, wantErr: errInvalidProcessLimits},
		{name: "zero timeout", pids: 32, wantErr: errInvalidProcessLimits},
		{name: "negative timeout", pids: 32, timeout: -time.Second, wantErr: errInvalidProcessLimits},
		{name: "invalid model", pids: 32, timeout: time.Minute, model: &invalidModel, wantErr: errInvalidModel},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options := RuntimeOptions{CPUs: "1", Memory: "6m", PIDs: test.pids, Timeout: test.timeout, Model: test.model}

			err := options.Validate()
			if !errors.Is(err, test.wantErr) {
				t.Errorf("Validate() = %v, want %v", err, test.wantErr)
			}

			updated, err := options.Apply(Profile{Environment: map[string]string{"CODEX_MODEL": "original"}})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("Apply() = %v, want %v", err, test.wantErr)
			}

			if test.wantErr != nil {
				return
			}

			wantModel := "original"
			if test.model != nil {
				wantModel = *test.model
			}

			if updated.Environment["CODEX_MODEL"] != wantModel {
				t.Errorf("applied model = %q, want %q", updated.Environment["CODEX_MODEL"], wantModel)
			}
		})
	}
}
