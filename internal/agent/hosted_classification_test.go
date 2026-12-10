package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// These public prompts are pinned to the verified publisher checkpoint for the incident.
const replayRevision = "40b00667cd99165a2bfe2be8941b580e73b3bac2"

type replayCase struct {
	name, operation, event, job, digest string
}

var classifierReplays = []replayCase{
	{"cumulonimbus", "op-classify-87b1008c3d0de5a01374e6986b0eb0e3", "evt-46718fc9fae32372ecb12a5f236d8bdb", "148789738993", "9b5b93913d9fa5b744788d4b3ce7351e41ce41bb98d5571d2349223357be43b5"},
	{"helm", "op-classify-16d65eec384d8bc8c6e8397cae651a07", "evt-a8ae994e1f7b51f3cb2ff14a1d0d7f4b", "147064691048", "393a6fbe49dc41703a26a03326894f533884a954b037c171cb1e900da254d52f"},
	{"signal-desktop", "op-classify-29bb9617968953a47a00cd5d3341c06f", "evt-3f2023397eaca72679263dbff6c0cd34", "146274328010", "9ca9d43b6f4e09edc9abff77a9fc1b6e43a19c3aa18c95409ad7e4ea0b4a9792"},
}

func (c replayCase) task(t *testing.T) Task {
	t.Helper()

	member := fmt.Sprintf("operations/%s/evidence/%s/public/job-%s-prompt.txt", c.operation, c.event, c.job)

	data, err := exec.CommandContext(t.Context(), "git", "show", replayRevision+":"+member).Output()
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != c.digest {
		t.Fatalf("archived prompt %s failed its digest check", c.name)
	}

	_, body, ok := bytes.Cut(data, []byte(operation.PromptTaskSeparator))

	var task Task
	if !ok || json.Unmarshal(body, &task) != nil || task.Repository != "snapcrafters/"+c.name || task.Purpose != Classify {
		t.Fatal("archived classifier task is invalid")
	}

	// Older jobs supplied v1 evidence. Exercise the result contract used on new scans.
	task.OutputContract = MaintenanceResultContract

	return task
}

// TestHostedClassifierReplay runs the production sandbox on three fixed historical inputs.
// The opt-in workflow supplies only the provider credential and publishes vetted session files.
func TestHostedClassifierReplay(t *testing.T) {
	root := os.Getenv("SNAPFORGE_CLASSIFIER_REPLAY")
	if root == "" {
		t.Skip("requires the opt-in classifier replay workflow")
	}

	profile, err := NewOpenCodeProfile(os.Getenv("AGENT_IMAGE"), filepath.Join(root, "private"), 8*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range classifierReplays {
		t.Run(c.name, func(t *testing.T) {
			task := c.task(t)

			checkout := t.TempDir()
			if err := PrepareClassificationCheckout(t.Context(), task.Repository, task.BaseSHA, checkout); err != nil {
				t.Fatal(err)
			}

			t.Run("historical", func(t *testing.T) {
				result, _ := c.run(t, profile, task, checkout, root, c.name)
				c.checkDisposition(t, result)
			})

			if c.name == "cumulonimbus" {
				t.Run("structured-correction", func(t *testing.T) {
					c.replayCorrection(t, profile, task, checkout, root)
				})
				t.Run("search-tools", func(t *testing.T) {
					task.Context = []string{"Check the classifier's read-only tools. Use glob to find .github/workflows/sync-version-with-upstream.yml and grep to find releases/latest in that workflow. Return an unknown verdict with your observations."}

					_, trace := c.run(t, profile, task, checkout, root, "search-tools")
					for _, label := range []string{"Tool: glob completed", "Tool: grep completed"} {
						if !strings.Contains("\n"+trace+"\n", "\n"+label+"\n") {
							t.Errorf("production sandbox did not record %s", label)
						}
					}
				})
			}
		})
	}
}

func (c replayCase) run(t *testing.T, profile Profile, task Task, checkout, root, label string) (Result, string) {
	t.Helper()

	evidence := EvidenceRecorder{Directory: filepath.Join(root, "public", label)}
	if err := os.Mkdir(evidence.Directory, 0o700); err != nil {
		t.Fatal(err)
	}

	input := RunInput{Profile: profile, Task: task, Workspace: checkout, OutputDirectory: t.TempDir(), EvidenceName: "job-" + c.job}
	started := time.Now()
	result, runErr := (Docker{Evidence: &evidence}).Run(t.Context(), input)

	var trace strings.Builder

	for _, ref := range evidence.Files {
		if ref.Kind != operation.PublicEvidenceSession {
			continue
		}

		data, err := os.ReadFile(filepath.Join(evidence.Directory, ref.Name))

		var session operation.AgentSession
		if err != nil || !ref.SafeContent(data) || json.Unmarshal(data, &session) != nil {
			t.Fatal("invalid public session")
		}

		cost := "unknown"
		if session.CostUSD != nil {
			cost = fmt.Sprintf("%.6f", *session.CostUSD)
		}

		t.Logf("%s status=%s cost_usd=%s", ref.Name, session.Status, cost)
		trace.WriteString(session.Transcript)
		trace.WriteByte('\n')
	}

	t.Logf("duration=%s input_tokens=%d output_tokens=%d disposition=%s", time.Since(started).Round(time.Second), result.InputTokens, result.OutputTokens, result.Disposition)

	if runErr != nil || result.validatedFor != Classify || result.Status != ResultCompleted {
		t.Fatalf("no validated classification (stage=%s)", FailureStage(runErr))
	}

	return result, trace.String()
}

// Supply one deliberately malformed first answer and exercise the real provider,
// entrypoint, validator, and session recorder on the correction even if all three
// historical cases return valid answers on the first try.
func (c replayCase) replayCorrection(t *testing.T, profile Profile, task Task, checkout, root string) {
	t.Helper()

	input := RunInput{Profile: profile, Task: task, Workspace: checkout, EvidenceName: "job-" + c.job}

	_, providerDir, err := prepareAttemptOutput(t.TempDir(), task)
	if err != nil {
		t.Fatal(err)
	}

	args, err := containerArguments(profile, checkout, providerDir, "snapforge-replay-correction", true)
	if err != nil {
		t.Fatal(err)
	}

	const firstAnswer = `opencode() {
  cat >/dev/null
  printf '%s\n' '{"type":"text","part":{"messageID":"fixture","text":"deliberately invalid JSON"}}'
}
export -f opencode
exec /usr/local/bin/snapforge-opencode`

	args = append(args[:len(args)-1], "bash", "-ec", firstAnswer)

	ctx, cancel := context.WithTimeout(t.Context(), profile.timeout)
	defer cancel()

	started := time.Now()

	execErr := dockerCommand(ctx, args...).Run()

	key, err := providerCredential(profile.credentialPath)
	if err != nil {
		t.Fatal(err)
	}

	result, runErr := providerResult(providerDir, key, task)
	if execErr != nil {
		runErr = &stageFailure{stage: containerFailure(ctx, execErr), cause: execErr}
	}

	evidence := EvidenceRecorder{Directory: filepath.Join(root, "public", "structured-correction")}
	if err := os.Mkdir(evidence.Directory, 0o700); err != nil {
		t.Fatal(err)
	}

	messages, err := messagesFor(Classify)
	if err != nil {
		t.Fatal(err)
	}

	if err := evidence.recordSessions(input, messages.Model, providerDir, result, runErr, false); err != nil {
		t.Fatal(err)
	}

	checkCorrectionSessions(t, evidence)

	if runErr != nil || result.validatedFor != Classify {
		t.Fatalf("real correction failed local validation (stage=%s status=%s)", FailureStage(runErr), result.Status)
	}

	c.checkDisposition(t, result)

	t.Logf("validated live correction after fixture rejection: duration=%s input_tokens=%d output_tokens=%d disposition=%s",
		time.Since(started).Round(time.Second), result.InputTokens, result.OutputTokens, result.Disposition)
}

func checkCorrectionSessions(t *testing.T, evidence EvidenceRecorder) {
	t.Helper()

	if len(evidence.Files) != 2 {
		t.Fatal("expected separate records for the first answer and its correction")
	}

	for i, ref := range evidence.Files {
		data, err := os.ReadFile(filepath.Join(evidence.Directory, ref.Name))

		var session operation.AgentSession
		if err != nil || !ref.SafeContent(data) || json.Unmarshal(data, &session) != nil {
			t.Fatal("invalid public correction session")
		}

		if i == 0 && (session.Status != "retried" || session.Result != "Expected a JSON value at line 1, column 1." || session.ValidatedFor != "" || len(session.Answer) != 0) {
			t.Error("first session did not retain the fixture's specific JSON rejection")
		}

		if i == 1 && (session.Status != ResultCompleted || session.ValidatedFor != Classify) {
			t.Errorf("correction returned status %s without a validated classification", session.Status)
		}
	}
}

// A well-formed answer can still point the monitor at the wrong action.
// The release lookup and clone proxy failed externally. The Signal Desktop
// job failed applying a source patch. Unknown is a valid inconclusive verdict.
func (c replayCase) checkDisposition(t *testing.T, result Result) {
	t.Helper()

	var allowed, diagnostic []string

	switch c.name {
	case "cumulonimbus":
		// The original evidence shows a 403 without its cause. The new
		// deterministic rule is tested separately against the full job log.
		allowed, diagnostic = []string{"unknown"}, []string{"403", "forbidden"}
	case "helm":
		allowed, diagnostic = []string{"transient", "unknown"}, []string{"501", "connect tunnel"}
	case "signal-desktop":
		allowed, diagnostic = []string{"non-transient", "unknown"}, []string{"hunk", ".rej", "patch failed", "patch does not apply", "failed to apply"}
	default:
		t.Fatalf("no expected diagnosis for %s", c.name)
	}

	if !slices.Contains(allowed, result.Disposition) {
		t.Errorf("%s disposition was %s, expected one of %v", c.name, result.Disposition, allowed)
	}

	if (result.Disposition == "unknown") != (result.Confidence < operation.ClassificationStrongConfidence) {
		t.Errorf("%s confidence %g does not match disposition %s", c.name, result.Confidence, result.Disposition)
	}

	citations := strings.ToLower(strings.Join(result.Evidence, "\n"))

	if !slices.ContainsFunc(diagnostic, func(term string) bool { return strings.Contains(citations, term) }) {
		t.Errorf("%s verdict omitted the failing diagnostic from its evidence", c.name)
	}
}
