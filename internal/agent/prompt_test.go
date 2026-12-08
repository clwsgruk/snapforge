package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestPublicPromptMatchesInvocationForSafeTasks(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		purpose := hegel.Draw(ht, hegel.SampledFrom([]Purpose{Classify, Remediate}))
		body := hegel.Draw(ht, hegel.Text().MaxSize(500))
		task := Task{Purpose: purpose, Repository: "owner/project", RepositoryRef: "/workspace", Context: []string{operation.Diagnostic(body)}, OutputContract: MaintenanceResultContract}

		messages, err := messagesFor(purpose)
		if err != nil {
			ht.Fatal(err)
		}

		wire, err := json.Marshal(task)
		if err != nil {
			ht.Fatal(err)
		}

		prompt, err := messages.publicPrompt(task, nil)

		want := "Model\n" + messages.Model + "\n\nSystem message\n" + messages.System + "\n\nUser message\n" + messages.user(wire)
		if err != nil || !operation.PublicPromptSafe(prompt) || string(prompt) != want ||
			!strings.HasSuffix(messages.Instructions, "\n\nRESULT JSON SCHEMA:\n"+operation.ResultSchema(purpose)) {
			ht.Fatalf("published prompt differs from invocation for %s: %v", purpose, err)
		}
	})
}

func TestToolActivityExcludesPrivateEventPayloads(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := hegel.Draw(ht, hegel.Text().MaxSize(512))
		status := hegel.Draw(ht, hegel.SampledFrom([]string{"completed", "error"}))
		state := map[string]string{"status": status, "input": secret, "output": secret, "error": secret}

		data, err := json.Marshal(map[string]any{"type": "tool_use", "part": map[string]any{"tool": "read", "state": state, "sessionID": secret}})
		if err != nil {
			ht.Fatal(err)
		}

		if got, _, _ := sessionEvents(bytes.NewReader(data), nil, true); got != "Tool: read "+status {
			ht.Fatalf("unexpected public activity: %q", got)
		}
	})
}

func TestAgentAuditSurvivesContainerFailure(t *testing.T) {
	installFakeDocker(t)
	input := boundaryRunInput(t)
	input.EvidenceName, input.Iteration = "round-1", 1
	input.Task.Guidance = "Read the fixture synthetic-provider-key"

	t.Setenv("SNAPFORGE_TEST_MODE", "interrupted")
	audit := &EvidenceRecorder{Directory: t.TempDir()}

	_, err := (Docker{Evidence: audit}).Run(t.Context(), input)
	if err == nil || len(audit.Files) != 2 {
		t.Fatalf("failed attempt evidence: %v, %v", audit.Files, err)
	}

	for _, ref := range audit.Files {
		data, err := os.ReadFile(filepath.Join(audit.Directory, ref.Name))
		if err != nil || operation.PayloadDigest(data) != ref.Digest || bytes.Contains(data, []byte("synthetic-provider-key")) {
			t.Fatalf("invalid public %s", ref.Name)
		}

		if ref.Kind == operation.PublicEvidenceSession && !strings.Contains(string(data), `"status":"agent-container"`) {
			t.Fatalf("missing failure status in %s", data)
		}
	}
}

func TestOversizedPromptKeepsInstructionsAndMarksOmission(t *testing.T) {
	messages, err := messagesFor(Classify)
	if err != nil {
		t.Fatal(err)
	}
	// Repeated, separately valid source lines overflow the whole-file bound.
	lines := make([]string, 150)
	for i := range lines {
		lines[i] = strings.Repeat("x", operation.MaxDiagnosticRunes)
	}

	data, err := messages.publicPrompt(Task{Purpose: Classify, Context: lines}, nil)
	if err != nil || !operation.PublicPromptSafe(data) || !strings.HasSuffix(string(data), operation.OmittedPromptTask) {
		t.Fatalf("oversized prompt omission: %v", err)
	}
}

func TestEvidenceLimitPreservesEarlierJobs(t *testing.T) {
	r := EvidenceRecorder{Files: make([]operation.PublicEvidenceRef, operation.MaxPublicEvidenceFiles)}

	err := r.prompt(RunInput{EvidenceName: "job-999"}, agentMessages{})
	if FailureStage(err) != "agent-evidence-limit" || len(r.Files) != operation.MaxPublicEvidenceFiles {
		t.Fatalf("evidence cap changed existing refs: %v", err)
	}
}
