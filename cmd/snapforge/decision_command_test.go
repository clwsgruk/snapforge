package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type decisionWorkerGitHub struct {
	fakeWorkerGitHub
	dashboard []byte
}

func (f *decisionWorkerGitHub) Get(_ context.Context, path string, target any) error {
	var value any

	switch {
	case strings.Contains(path, "/git/ref/"):
		value = map[string]any{"object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)}}
	case strings.Contains(path, "/commits/"):
		value = map[string]any{
			"sha": strings.Repeat("a", 40),
			"commit": map[string]any{
				"author":       map[string]any{"email": "363120791+snapforge-publisher[bot]@users.noreply.github.com"},
				"committer":    map[string]any{"email": "noreply@github.com"},
				"verification": map[string]any{"verified": true},
			},
			"author":    map[string]any{"id": 363120791, "login": "snapforge-publisher[bot]", "type": "Bot"},
			"committer": map[string]any{"id": 19864447, "login": "web-flow", "type": "User"},
		}
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(encoded, target)
}

func (f *decisionWorkerGitHub) RawContents(context.Context, string, string, string) ([]byte, error) {
	f.calls++

	return f.dashboard, f.err
}

func TestDecisionCommandRecordsStaleBinding(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	dashboard := ledger.EmptyDashboard("test", now)
	dashboard.PendingActions = []snapshot.PendingAction{{
		ID: "action-one", Repository: "snapcrafters/example", FindingID: "finding-one", ProposalID: "proposal-one",
		State: snapshot.ActionPending, BindingHash: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CreatedAt: now.Add(-time.Hour), Review: &snapshot.ProposalReview{},
	}}

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatalf("encode dashboard: %v", err)
	}

	client := &decisionWorkerGitHub{dashboard: encoded}
	output := filepath.Join(t.TempDir(), "envelope.json")
	t.Setenv("GITHUB_TOKEN", "test-token")

	err = executeWorkerCommand(t, testWorkerDependencies(client, nil), "decision",
		"--operation-id=op-decision-req-stale", "--request-id=req-stale", "--action=approve", "--subject-id=action-one",
		"--action-id=action-one", "--expected-binding=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"--repository=snapcrafters/example", "--finding-id=finding-one", "--proposal-id=proposal-one",
		"--run-id=42", "--output="+output)
	if err != nil {
		t.Fatalf("decision command: %v", err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read decision envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil {
		t.Fatalf("decode decision envelope: %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding || envelope.RequestID != "req-stale" {
		t.Fatalf("decision envelope = %+v", envelope)
	}
}

func TestDecisionNormalizeAccountsForMissingWorkerOutput(t *testing.T) {
	output := filepath.Join(t.TempDir(), "envelope.json")
	githubOutput := filepath.Join(t.TempDir(), "github-output")

	err := executeWorkerCommand(t, testWorkerDependencies(&fakeWorkerGitHub{}, nil), "decision", "--normalize",
		"--operation-id=op-decision-req-missing", "--request-id=req-missing", "--action=reject", "--subject-id=action-one",
		"--action-id=action-one", "--expected-binding=fixture-binding", "--repository=snapcrafters/example", "--run-id=42", "--step-outcome=failure",
		"--input="+filepath.Join(t.TempDir(), "missing.json"), "--output="+output, "--github-output="+githubOutput)
	if err != nil {
		t.Fatalf("decision --normalize: %v", err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read normalized envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != operation.OutcomeWorkerError {
		t.Fatalf("normalized envelope = %+v, err = %v", envelope, err)
	}

	outputs, err := os.ReadFile(githubOutput)
	if err != nil || !strings.Contains(string(outputs), "outcome=worker-error\n") ||
		!strings.Contains(string(outputs), "event-id="+envelope.EventID+"\n") {
		t.Fatalf("GitHub outputs = %q, err = %v", outputs, err)
	}
}
