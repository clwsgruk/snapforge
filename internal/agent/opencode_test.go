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

	"github.com/clwsgruk/snapforge/internal/operation"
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

func TestOpenCodeEntrypointAdaptsUsageAndProviderFailures(t *testing.T) {
	entrypoint := filepath.Join(t.TempDir(), "snapforge-agent")

	build := exec.CommandContext(t.Context(), "go", "build", "-o", entrypoint, "../../cmd/snapforge-agent")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build container entrypoint: %v: %s", err, out)
	}

	for _, test := range []struct {
		name         string
		event        string
		retryReply   string
		retryHTTP    int
		retryReason  string
		providerErr  string
		wantModel    string
		wantStatus   string
		purpose      Purpose
		wantExit     int
		wantEvidence string
		legacy       bool
	}{
		{
			name: "pinned CLI step events", legacy: true,
			event: `{"type":"step_finish","part":{"id":"part-1","tokens":{"input":12,"output":3}}}
{"type":"step_finish","part":{"id":"part-1","tokens":{"input":12,"output":3}}}
{"type":"step_finish","part":{"id":"part-2","tokens":{"input":5,"output":11}}}
{"type":"step_finish","part":"noise"}
{"type":"step_finish","part":{"id":"bad-shape","tokens":[]}}`,
			wantModel: "openrouter/z-ai/glm-5.3", wantStatus: ResultCompleted,
		},
		{
			name: "structured refusal despite successful shell exit", purpose: Classify,
			event:      `{"type":"error","error":{"type":"provider.api","message":"content_policy_violation"}}`,
			wantStatus: ResultProviderRefusal,
		},
		{name: "provider refusal on stderr", purpose: Classify, providerErr: "provider refused the request", wantStatus: ResultProviderRefusal},
		{name: "pinned CLI provider authentication failure", purpose: Classify, event: `{"type":"error","error":{"type":"provider.auth","message":"Invalid credentials","status":401}}`, wantStatus: ResultProviderUnavailable},
		{name: "local worker error", purpose: Classify, providerErr: "unexpected local exception", wantExit: 70},
		{
			name: "read-only classifier returns final JSON without writing a file", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"tool-message","text":"Checking logs"}}
{"type":"text","part":{"messageID":"final","text":"{\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[]"}}
{"type":"text","part":{"messageID":"final","text":",\"disposition\":\"unknown\",\"confidence\":0.2}"}}
{"type":"step_finish","part":{"id":"final","tokens":{"input":17,"output":14}}}`,
			wantStatus: ResultCompleted, wantModel: "openrouter/z-ai/glm-5.3-flash",
		},
		{
			name: "classifier wraps a single evidence sentence and accepts the echoed contract", legacy: true, purpose: Classify,
			event: `{"type":"text","part":{"messageID":"final","text":"{\"output_contract\":\"maintenance-agent-result-v1\",\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":\"one fixture line\",\"disposition\":\"unknown\",\"confidence\":0.2}"}}
{"type":"step_finish","part":{"id":"final","tokens":{"input":17,"output":14}}}`,
			wantStatus: ResultCompleted, wantModel: "openrouter/z-ai/glm-5.3-flash", wantEvidence: "one fixture line",
		},
		{
			name: "classifier rejects a credential in a discarded task field", purpose: Classify,
			event:    `{"type":"text","part":{"messageID":"final","text":"{\"output_contract\":\"synthetic-provider-key\",\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[],\"disposition\":\"unknown\",\"confidence\":0.2}"}}`,
			wantExit: 71,
		},
		{
			name: "current classifier requires the evidence array", purpose: Classify,
			retryReply: correctionReply(`{"status":"completed","summary":"fixture","evidence":"single sentence","disposition":"unknown","confidence":0.2}`),
			event:      `{"type":"text","part":{"messageID":"final","text":"{\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":\"single sentence\",\"disposition\":\"unknown\",\"confidence\":0.2}"}}`,
			wantExit:   69, retryReason: "Retry after invalid classifier fields.",
		},
		{
			name: "classifier rejects confidence supplied as prose", purpose: Classify,
			retryReply: correctionReply(`{"status":"completed","summary":"fixture","evidence":[],"disposition":"unknown","confidence":"likely"}`),
			event:      `{"type":"text","part":{"messageID":"final","text":"{\"status\":\"completed\",\"summary\":\"fixture\",\"evidence\":[],\"disposition\":\"unknown\",\"confidence\":\"likely\"}"}}`,
			wantExit:   69, retryReason: "Retry after invalid classifier fields.",
		},
		{
			name: "non-JSON classifier answer stays private", purpose: Classify,
			retryReply: correctionReply("sensitive fixture text"),
			event:      `{"type":"text","part":{"messageID":"final","text":"sensitive fixture text"}}`, wantExit: 68, retryReason: "Retry after invalid classifier JSON.",
		},
		{
			name: "structured correction recovers with its own verdict and both usage totals", purpose: Classify,
			event: `{"type":"tool_use","part":{"tool":"read","state":{"status":"completed","input":{"path":"/workspace/../output/prompt.txt"},"output":"sensitive fixture text"}}}
{"type":"tool_use","part":{"tool":"read","state":{"status":"completed","input":{"path":"/run/agent-credentials/openrouter"},"output":"synthetic-provider-key"}}}
{"type":"tool_use","part":{"tool":"read","state":{"status":"completed","input":{"path":"/workspace/snap/snapcraft.yaml"},"output":"source fixture for the correction"}}}
{"type":"text","part":{"messageID":"final","text":"sensitive fixture text"}}
{"type":"step_finish","part":{"id":"snapforge-correction-usage","cost":0.01,"tokens":{"input":10,"output":8}}}`,
			retryReason: "Retry after invalid classifier JSON.",
			retryReply:  correctionReply(`{"status":"completed","summary":"second answer","disposition":"unknown","confidence":0.2,"evidence":["second answer"]}`),
			wantStatus:  ResultCompleted, wantModel: "openrouter/z-ai/glm-5.3-flash", wantEvidence: "second answer",
		},
		{
			name: "provider returns percentage confidence despite structured output", purpose: Classify,
			event:       `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryReply:  correctionReply(`{"status":"completed","summary":"failure","evidence":["error"],"disposition":"non-transient","confidence":95}`),
			retryReason: "Retry after invalid classifier JSON.", wantExit: 69,
		},
		{
			name: "credential in corrected verdict", purpose: Classify,
			event:       `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryReply:  correctionReply(`{"status":"completed","summary":"synthetic-provider-key","evidence":[],"disposition":"unknown","confidence":0.2}`),
			retryReason: "Retry after invalid classifier JSON.", wantExit: 71,
		},
		{
			name: "correction provider unavailable", purpose: Classify,
			event:       `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryReply:  `{"error":{"code":503,"message":"unavailable"}}`,
			retryReason: "Retry after invalid classifier JSON.", wantStatus: ResultProviderUnavailable,
		},
		{
			name: "explicit refusal in forbidden response", purpose: Classify,
			event:     `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryHTTP: 403, retryReply: `{"error":{"code":403,"message":"content_filter"}}`,
			retryReason: "Retry after invalid classifier JSON.", wantStatus: ResultProviderRefusal,
		},
		{
			name: "forbidden access to provider", purpose: Classify,
			event:     `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryHTTP: 403, retryReply: `{"error":{"code":403,"message":"Permission denied"}}`,
			retryReason: "Retry after invalid classifier JSON.", wantStatus: ResultProviderUnavailable,
		},
		{
			name: "non-string correction content", purpose: Classify,
			event:       `{"type":"text","part":{"messageID":"first","text":"private answer"}}`,
			retryReply:  `{"choices":[{"finish_reason":"stop","message":{"content":64}}]}`,
			retryReason: "Retry after invalid classifier JSON.", wantExit: 67,
		},
		{
			name: "missing final answer then provider refusal", purpose: Classify,
			event: `{"type":"text","part":{"messageID":"old","text":"{\"disposition\":\"transient\",\"confidence\":1}"}}
{"type":"tool_use","part":{"tool":"read","state":{"status":"completed"}}}`,
			retryReply:  `{"choices":[{"finish_reason":"content_filter","message":{"refusal":"withheld"}}]}`,
			retryReason: "Retry after missing classifier answer.", wantStatus: ResultProviderRefusal,
		},
		{
			name: "unusable fields then empty retry", purpose: Classify,
			event:       `{"type":"text","part":{"messageID":"final","text":"{\"confidence\":1}"}}`,
			retryReply:  correctionReply(""),
			retryReason: "Retry after invalid classifier fields.", wantExit: 67,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := t.TempDir()

			purpose := test.purpose
			if purpose == "" {
				purpose = Remediate
			}

			contract := MaintenanceResultContract
			if test.legacy {
				contract = "maintenance-agent-result-v1"
			}

			task := filepath.Join(output, "task.json")
			if err := os.WriteFile(task, []byte(`{"purpose":"`+string(purpose)+`","output_contract":"`+contract+`"}`), 0o600); err != nil {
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

			for name, contents := range map[string]string{"first": test.event, "stderr": test.providerErr} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(contents+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			script := `#!/bin/sh
set -eu
cd "$MAINTENANCE_OUTPUT"
[ "$OPENROUTER_API_KEY" = synthetic-provider-key ]
[ ! -e received-first ] || exit 1
cat >received-first
printf 'modified after the first invocation started\n' >prompt.txt
fixtures=$(dirname "$0")
if [ -n "$(cat "$fixtures/stderr")" ]; then cat "$fixtures/stderr" >&2; exit 1; fi
cat "$fixtures/first"
printf '%s\n' '{"status":"completed","summary":"done"}' >result.json
`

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
			requests := correctionProvider(t, test.retryHTTP, test.retryReply)

			command := exec.CommandContext(t.Context(), entrypoint, "run")

			combined, err := command.CombinedOutput()

			received, readErr := os.ReadFile(filepath.Join(output, "received-first"))
			if readErr != nil || string(received) != messages.user(taskData) {
				t.Fatalf("provider received a different prompt: %v", readErr)
			}

			checkCorrectionRequest(t, requests, test.retryReason, string(taskData), strings.Contains(test.event, "source fixture for the correction"))

			root, rootErr := os.OpenRoot(output)
			if rootErr != nil {
				t.Fatal(rootErr)
			}
			defer func() { _ = root.Close() }()

			activity := readSession(root, "transcript.jsonl", nil, false).text
			if strings.Contains(activity, "sensitive fixture text") || strings.Contains(activity, "synthetic-provider-key") ||
				(test.retryReason != "" && strings.Count(activity, test.retryReason) != 1) {
				t.Fatalf("unexpected public retry activity %q", activity)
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

			result, err := providerResult(output, []byte("synthetic-provider-key"), Task{Purpose: purpose, OutputContract: contract})
			if err != nil || result.Status != test.wantStatus {
				t.Fatalf("result status = %q, err=%v; want %q", result.Status, err, test.wantStatus)
			}

			if test.wantEvidence != "" && (len(result.Evidence) != 1 || result.Evidence[0] != test.wantEvidence ||
				result.Disposition != "unknown" || result.Confidence != 0.2) {
				t.Fatal("classifier adaptation changed a verdict or its evidence")
			}

			if test.retryReply != "" && test.wantStatus == ResultCompleted {
				input := boundaryRunInput(t)

				input.Task.Purpose, input.EvidenceName = purpose, "job-42"
				if purpose == Remediate {
					input.EvidenceName, input.Iteration = "round-1", 1
				}

				audit := EvidenceRecorder{Directory: t.TempDir()}
				if err := audit.recordSessions(input, messages.Model, output, result, nil, false); err != nil {
					t.Fatal(err)
				}

				for i, want := range []string{input.EvidenceName + "-session.json", input.EvidenceName + "-retry-session.json"} {
					data, err := os.ReadFile(filepath.Join(audit.Directory, want))

					var session operation.AgentSession
					if err != nil || json.Unmarshal(data, &session) != nil || session.CostUSD == nil || *session.CostUSD != float64(i+1)/100 ||
						session.Model != messages.Model || !operation.PublicSessionSafe(data) || (session.ValidatedFor == Classify) != (i == 1) || (len(session.Answer) > 0) != (i == 1) || strings.Contains(string(data), "sensitive fixture text") ||
						(session.Status == "retried") != (i == 0) ||
						(purpose == Classify && strings.Contains(session.Result, "second answer") != (i == 1)) {
						t.Fatalf("incorrect evidence for %s: %s, %v", want, data, err)
					}
				}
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
