package agent

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestTrustedOpenCodeConfiguration(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("container", "opencode.json"))
	if err != nil {
		t.Fatalf("read OpenCode profile: %v", err)
	}

	var profile struct {
		Agents map[string]struct {
			Model string `json:"model"`
		} `json:"agents"`
		Providers map[string]struct {
			Settings struct {
				APIKey  string `json:"apiKey"`
				BaseURL string `json:"baseURL"`
			} `json:"settings"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatalf("decode OpenCode profile: %v", err)
	}

	repair, triage := profile.Agents["repair"].Model, profile.Agents["triage"].Model
	if repair == "" || triage == "" || repair == triage || !strings.HasPrefix(repair, "openrouter/") || !strings.HasPrefix(triage, "openrouter/") {
		t.Fatalf("repair/triage models are not independently pinned in OpenRouter: %q / %q", repair, triage)
	}

	provider := profile.Providers["openrouter"]
	if provider.Settings.APIKey != "{env:OPENROUTER_API_KEY}" || provider.Settings.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("unexpected provider configuration: %#v", provider)
	}

	text := string(data)
	if strings.Contains(strings.ToLower(text), "z.ai") {
		t.Fatal("trusted profile contains retired routing")
	}
}

func TestOpenCodeEntrypointSyntax(t *testing.T) {
	command := exec.CommandContext(t.Context(), "bash", "-n", filepath.Join("container", "opencode-entrypoint.sh"))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("OpenCode entrypoint syntax: %v: %s", err, output)
	}
}

func TestOpenCodeEntrypointAdaptsUsageAndProviderFailures(t *testing.T) {
	for _, test := range []struct {
		name         string
		event        string
		providerErr  string
		wantModel    string
		wantStatus   string
		purpose      Purpose
		wantExit     int
		wantEvidence string
	}{
		{
			name: "pinned CLI step events",
			event: `{"type":"step_finish","part":{"id":"part-1","tokens":{"input":12,"output":3}}}
{"type":"step_finish","part":{"id":"part-1","tokens":{"input":12,"output":3}}}
{"type":"step_finish","part":{"id":"part-2","tokens":{"input":5,"output":11}}}`,
			wantModel: "openrouter/anthropic/claude-sonnet-5.5", wantStatus: ResultCompleted,
		},
		{
			name:       "structured refusal despite successful shell exit",
			event:      `{"type":"error","error":{"type":"provider.api","message":"content_policy_violation"}}`,
			wantStatus: ResultProviderRefusal,
		},
		{name: "provider refusal on stderr", providerErr: "provider refused the request", wantStatus: ResultProviderRefusal},
		{name: "pinned CLI provider authentication failure", event: `{"type":"error","error":{"type":"provider.auth","message":"Invalid credentials","status":401}}`, wantStatus: ResultProviderUnavailable},
		{name: "local worker error", providerErr: "unexpected local exception", wantExit: 70},
		{
			name: "read-only classifier returns final JSON without writing a file", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"tool-message","text":"Checking logs"}}
{"type":"text","part":{"messageID":"final","text":"{\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[]"}}
{"type":"text","part":{"messageID":"final","text":",\"disposition\":\"unknown\",\"confidence\":0.2}"}}
{"type":"step_finish","part":{"id":"final","tokens":{"input":17,"output":14}}}`,
			wantStatus: ResultCompleted, wantModel: "openrouter/openai/gpt-6.1-sol",
		},
		{
			name: "classifier wraps a single evidence sentence and accepts the echoed contract", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"final","text":"{\"output_contract\":\"maintenance-agent-result-v1\",\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":\"one fixture line\",\"disposition\":\"unknown\",\"confidence\":0.2}"}}
{"type":"step_finish","part":{"id":"final","tokens":{"input":17,"output":14}}}`,
			wantStatus: ResultCompleted, wantModel: "openrouter/openai/gpt-6.1-sol", wantEvidence: "one fixture line",
		},
		{
			name: "classifier rejects a credential in a discarded task field", purpose: Classify,
			event:    `{"type":"text","part":{"messageID":"final","text":"{\"output_contract\":\"synthetic-provider-key\",\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[],\"disposition\":\"unknown\",\"confidence\":0.2}"}}`,
			wantExit: 67,
		},
		{
			name: "classifier rejects confidence supplied as prose", purpose: Classify,
			event:    `{"type":"text","part":{"messageID":"final","text":"{\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[],\"disposition\":\"unknown\",\"confidence\":\"likely\"}"}}`,
			wantExit: 67,
		},
		{
			name: "non-JSON classifier answer stays private", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"final","text":"sensitive fixture text"}}`, wantExit: 67,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := t.TempDir()

			purpose := test.purpose
			if purpose == "" {
				purpose = Remediate
			}

			task := filepath.Join(output, "task.json")
			if err := os.WriteFile(task, []byte(`{"purpose":"`+string(purpose)+`","output_contract":"maintenance-agent-result-v1"}`), 0o600); err != nil {
				t.Fatalf("write task: %v", err)
			}

			bin := t.TempDir()

			script := "#!/bin/sh\n[ \"$OPENROUTER_API_KEY\" = synthetic-provider-key ] || exit 1\n"
			if test.providerErr != "" {
				script += "echo '" + test.providerErr + "' >&2\nexit 1\n"
			} else {
				script += "printf '%s\\n' '" + test.event + "'\n"
				script += "printf '%s\\n' '{\"status\":\"completed\",\"summary\":\"done\"}' > \"$MAINTENANCE_OUTPUT/result.json\"\n"
			}

			if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
				t.Fatalf("install fake OpenCode: %v", err)
			}

			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			key := filepath.Join(t.TempDir(), "openrouter")
			if err := os.WriteFile(key, []byte("synthetic-provider-key"), 0o600); err != nil {
				t.Fatalf("write key: %v", err)
			}

			t.Setenv("SNAPFORGE_OPENROUTER_KEY_FILE", key)
			t.Setenv("MAINTENANCE_TASK", task)
			t.Setenv("MAINTENANCE_OUTPUT", output)
			t.Setenv("SNAPFORGE_OPENCODE_CONFIG", filepath.Join("container", "opencode.json"))

			command := exec.CommandContext(t.Context(), "bash", filepath.Join("container", "opencode-entrypoint.sh"))

			combined, err := command.CombinedOutput()
			if test.wantExit != 0 {
				exit, ok := errors.AsType[*exec.ExitError](err)
				if !ok || exit.ExitCode() != test.wantExit || strings.Contains(string(combined), "sensitive fixture text") ||
					strings.Contains(string(combined), "synthetic-provider-key") {
					t.Fatalf("adapter failed to account for the error privately: %v: %s", err, combined)
				}

				return
			}

			if err != nil || strings.Contains(string(combined), "synthetic-provider-key") {
				t.Fatalf("unexpected adapter output: %v: %s", err, combined)
			}

			resultData, err := os.ReadFile(filepath.Join(output, "result.json"))
			if err != nil {
				t.Fatalf("read adapted result: %v", err)
			}

			result, err := decodeMaintenanceResult(resultData)
			if err != nil || result.Status != test.wantStatus {
				t.Fatalf("result status = %q, err=%v; want %q", result.Status, err, test.wantStatus)
			}

			if test.wantEvidence != "" && (len(result.Evidence) != 1 || result.Evidence[0] != test.wantEvidence ||
				result.Disposition != "unknown" || result.Confidence != 0.2) {
				t.Fatal("classifier adaptation changed a verdict or its evidence")
			}

			if test.wantStatus != ResultCompleted {
				return
			}

			usageData, err := os.ReadFile(filepath.Join(output, "usage.json"))
			if err != nil {
				t.Fatalf("read adapted usage: %v", err)
			}

			usage, err := decodeUsage(usageData)
			if err != nil || usage.Model != test.wantModel || usage.InputTokens != 17 || usage.OutputTokens != 14 {
				t.Fatalf("usage = %#v, err=%v", usage, err)
			}

			if strings.Contains(string(usageData), "cost") {
				t.Fatal("usage artifact contains price data")
			}
		})
	}
}

func TestOpenCodeProfile(t *testing.T) {
	directory := privateSandboxFixture(t)
	hegel.Test(t, func(ht *hegel.T) {
		image := "ghcr.io/clwsgruk/snapforge-agent@sha256:" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{64}`, true))

		timeout := time.Duration(hegel.Draw(ht, hegel.Integers[int](0, 8))) * time.Minute

		profile, err := NewOpenCodeProfile(image, directory, timeout)
		if err != nil {
			ht.Fatalf("construct OpenCode profile: %v", err)
		}

		if timeout == 0 {
			timeout = 45 * time.Minute
		}

		if profile.image != image || profile.credentialPath != filepath.Join(directory, sandboxKeyFile) || profile.timeout != timeout {
			ht.Fatalf("unexpected OpenCode profile: %+v", profile)
		}
	}, hegel.WithTestCases(40))
}

func TestOpenCodeProfileRejectsUnpinnedImages(t *testing.T) {
	directory := privateSandboxFixture(t)
	hegel.Test(t, func(ht *hegel.T) {
		digest := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{1,63}`, true))

		_, err := NewOpenCodeProfile(sandboxAgentRepo+"@sha256:"+digest, directory, 0)
		if !errors.Is(err, errOpenCodeImage) {
			ht.Fatalf("incomplete image digest error = %v, want invalid OpenCode image", err)
		}
	}, hegel.WithTestCases(40))
}
