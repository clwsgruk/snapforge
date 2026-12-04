package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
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
			wantModel: "openrouter/z-ai/glm-5.3", wantStatus: ResultCompleted,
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
			wantStatus: ResultCompleted, wantModel: "openrouter/z-ai/glm-5.3-flash",
		},
		{
			name: "classifier wraps a single evidence sentence and accepts the echoed contract", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"final","text":"{\"output_contract\":\"maintenance-agent-result-v1\",\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":\"one fixture line\",\"disposition\":\"unknown\",\"confidence\":0.2}"}}
{"type":"step_finish","part":{"id":"final","tokens":{"input":17,"output":14}}}`,
			wantStatus: ResultCompleted, wantModel: "openrouter/z-ai/glm-5.3-flash", wantEvidence: "one fixture line",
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

			messages, err := messagesFor(purpose)
			if err != nil {
				t.Fatal(err)
			}

			taskData, err := os.ReadFile(task)
			if err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(output, "prompt.txt"), []byte(messages.user(taskData)), 0o600); err != nil {
				t.Fatal(err)
			}

			bin := t.TempDir()

			script := "#!/bin/sh\ncat > \"$MAINTENANCE_OUTPUT/received-prompt.txt\"\n[ \"$OPENROUTER_API_KEY\" = synthetic-provider-key ] || exit 1\n"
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

			received, readErr := os.ReadFile(filepath.Join(output, "received-prompt.txt"))
			if readErr != nil || string(received) != messages.user(taskData) {
				t.Fatalf("provider received a different prompt: %v", readErr)
			}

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
		hash := hegel.Draw(ht, hegel.Binary(sha256.Size, sha256.Size))
		image := "sha256:" + hex.EncodeToString(hash)
		timeout := hegel.Draw(ht, hegel.Integers[time.Duration](math.MinInt64, math.MaxInt64))

		profile, err := NewOpenCodeProfile(image, directory, timeout)
		if err != nil {
			ht.Fatalf("construct OpenCode profile: %v", err)
		}

		if timeout <= 0 {
			timeout = 45 * time.Minute
		}

		if profile.image != image || profile.credentialPath != filepath.Join(directory, sandboxKeyFile) || profile.timeout != timeout {
			ht.Fatalf("unexpected OpenCode profile: %+v", profile)
		}
	})
}

func TestOpenCodeProfileAcceptsOnlyLocalImageIDs(t *testing.T) {
	directory := privateSandboxFixture(t)
	hegel.Test(t, func(ht *hegel.T) {
		hash := hegel.Draw(ht, hegel.Binary(sha256.Size, sha256.Size))
		digest := hex.EncodeToString(hash)
		image := "sha256:" + digest
		pos := hegel.Draw(ht, hegel.Integers(0, len(digest)-1))
		badChar := hegel.Draw(ht, hegel.SampledFrom([]string{"F", "g", "/", ":", " ", "\x00", "\n", "ａ"}))

		for _, candidate := range []string{
			image, "sha256:" + strings.Repeat("0", 64), "sha256:" + strings.Repeat("f", 64),
			hegel.Draw(ht, hegel.Text()), "", digest, "sha256:", "SHA256:" + digest,
			image[:len(image)-1], image + "0", image + "\n",
			"ghcr.io/clwsgruk/snapforge-agent@" + image, "snapforge-agent:ci",
			"sha256:" + digest[:pos] + badChar + digest[pos+1:],
		} {
			suffix, prefixed := strings.CutPrefix(candidate, "sha256:")
			raw, decodeErr := hex.DecodeString(suffix)
			valid := prefixed && decodeErr == nil && len(raw) == sha256.Size && hex.EncodeToString(raw) == suffix

			wantImage, wantErr := "", errOpenCodeImage
			if valid {
				wantImage, wantErr = candidate, nil
			}

			profile, err := NewOpenCodeProfile(candidate, directory, 0)
			if !errors.Is(err, wantErr) || profile.image != wantImage {
				ht.Fatalf("image %q produced %q, error %v; want %q, error %v", candidate, profile.image, err, wantImage, wantErr)
			}
		}
	})
}

func TestOpenCodeProfileRequiresPrivateDirectory(t *testing.T) {
	directory := privateSandboxFixture(t)

	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(directory, alias); err != nil {
		t.Fatal(err)
	}

	image := "sha256:" + strings.Repeat("0", 64)
	if _, err := NewOpenCodeProfile(image, alias, 0); !errors.Is(err, errSymlinkDirectory) {
		t.Fatalf("credential directory symlink: %v", err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		mode := hegel.Draw(ht, hegel.Integers[uint32](0, 0o777))
		if err := os.Chmod(directory, os.FileMode(mode)); err != nil {
			ht.Fatal(err)
		}

		var wantErr error
		if mode != 0o700 {
			wantErr = errSandboxWorkDir
		}

		if _, err := NewOpenCodeProfile(image, directory, 0); !errors.Is(err, wantErr) {
			ht.Fatalf("credential directory mode %04o: got %v, want %v", mode, err, wantErr)
		}
	})
}
