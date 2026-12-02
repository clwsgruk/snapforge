package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func actionRequestFixture(kind operation.Kind) action.OperatorRequest {
	return action.OperatorRequest{
		SchemaVersion:   "snapforge-action-request-v1",
		OperationID:     "op-" + string(kind) + "-req-action",
		RequestID:       "req-action",
		Action:          operation.ActionRerun,
		SubjectID:       "action-one",
		ExpectedBinding: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Actor:           operation.OperatorActor,
		Subject:         operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"},
		Lineage:         operation.Lineage{ParentOperationID: "op-repair-one"},
	}
}

func TestActionDecideAndNormalizeShareRequestAndActionsRun(t *testing.T) {
	directory := t.TempDir()
	request := actionRequestFixture(operation.KindDecision)
	requestPath := filepath.Join(directory, "request.json")
	stepOutput := filepath.Join(directory, "github-output")

	for key, value := range map[string]string{
		"SNAPFORGE_OPERATION_ID": request.OperationID, "SNAPFORGE_REQUEST_ID": request.RequestID,
		"SNAPFORGE_ACTION": string(request.Action), "SNAPFORGE_SUBJECT_ID": request.SubjectID,
		"SNAPFORGE_EXPECTED_BINDING": request.ExpectedBinding, "SNAPFORGE_ACTOR": request.Actor,
		"SNAPFORGE_REPOSITORY": request.Subject.Repository, "SNAPFORGE_FINDING_ID": request.Subject.FindingID,
		"SNAPFORGE_ACTION_ID": request.Subject.ActionID, "SNAPFORGE_PARENT_OPERATION_ID": request.Lineage.ParentOperationID,
		"SNAPFORGE_GUIDANCE": "", "SNAPFORGE_PROPOSAL_ID": "", "SNAPFORGE_RETRY_OF": "",
	} {
		t.Setenv(key, value)
	}

	offline := testWorkerDependencies(nil, io.ErrUnexpectedEOF)
	if err := executeWorkerCommand(t, offline, "action", "prepare", "--kind", "decision", "--output", requestPath); err != nil {
		t.Fatalf("action prepare: %v", err)
	}

	decoded, err := action.ReadOperatorRequest(requestPath, operation.KindDecision)
	if err != nil || decoded != request {
		t.Fatalf("prepared request = %+v, err = %v", decoded, err)
	}

	info, err := os.Stat(requestPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("request mode = %v, err = %v", info, err)
	}

	t.Setenv("SNAPFORGE_REPOSITORY", "invalid repository")

	err = executeWorkerCommand(t, offline, "action", "prepare", "--kind", "decision", "--output", requestPath)
	if !errors.Is(err, action.ErrOperatorRequest) {
		t.Fatalf("action prepare with invalid repository: %v", err)
	}

	decoded, err = action.ReadOperatorRequest(requestPath, operation.KindDecision)
	if err != nil || decoded != request {
		t.Fatalf("rejected preparation replaced the request: %+v, err = %v", decoded, err)
	}

	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "82")
	t.Setenv("GITHUB_RUN_ATTEMPT", "3")
	t.Setenv("GITHUB_OUTPUT", stepOutput)
	t.Setenv("GITHUB_TOKEN", "controller-token")

	dependencies := testWorkerDependencies(nil, nil)
	dashboard := ledger.EmptyDashboard("test", dependencies.now())

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatalf("encode dashboard: %v", err)
	}

	client := &decisionWorkerGitHub{dashboard: encoded}
	dependencies = testWorkerDependencies(client, nil)

	legacyPath := filepath.Join(directory, "legacy.json")
	if err := executeWorkerCommand(t, dependencies, "decision",
		"--operation-id", request.OperationID, "--request-id", request.RequestID, "--action", string(request.Action),
		"--subject-id", request.SubjectID, "--expected-binding", request.ExpectedBinding, "--actor", request.Actor,
		"--repository", request.Subject.Repository, "--action-id", request.Subject.ActionID, "--finding-id", request.Subject.FindingID,
		"--parent-operation-id", request.Lineage.ParentOperationID,
		"--run-repository", "clwsgruk/snapforge", "--run-id", "82", "--run-attempt", "3", "--output", legacyPath,
	); err != nil {
		t.Fatalf("legacy decision: %v", err)
	}

	if err := executeWorkerCommand(t, dependencies, "action", "decide", "--request", requestPath, "--work-dir", directory); err != nil {
		t.Fatalf("action decide: %v", err)
	}

	if err := executeWorkerCommand(t, offline, "action", "normalize-decision", "--request", requestPath,
		"--work-dir", directory, "--step-outcome", "success"); err != nil {
		t.Fatalf("action normalize-decision: %v", err)
	}

	legacy, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatalf("read legacy envelope: %v", err)
	}

	for _, name := range []string{"envelope-raw.json", "envelope.json"} {
		encoded, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil || !bytes.Equal(encoded, legacy) {
			t.Fatalf("%s differs from legacy envelope: %v", name, err)
		}
	}

	output, err := os.ReadFile(stepOutput)
	if err != nil || !strings.Contains(string(output), "outcome=stale-binding\n") ||
		!strings.Contains(string(output), "producer-attempt=3\n") {
		t.Fatalf("GitHub outputs = %q, err = %v", output, err)
	}
}

func TestActionNormalizeApplyUsesDecisionProducer(t *testing.T) {
	directory := t.TempDir()
	request := actionRequestFixture(operation.KindApply)
	requestPath := filepath.Join(directory, "request.json")

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	if err := os.WriteFile(requestPath, data, 0o600); err != nil {
		t.Fatalf("write request: %v", err)
	}

	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 95, Attempt: 2}
	t.Setenv("GITHUB_REPOSITORY", run.Repository)
	t.Setenv("GITHUB_RUN_ID", "95")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_OUTPUT", "")

	intent := operation.NewIntent(request.Action, request.SubjectID, request.ExpectedBinding, "")
	envelope := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-apply-action", OperationID: request.OperationID,
		Kind: operation.KindApply, Status: operation.StatusSkipped, Outcome: operation.OutcomeSkippedNoWriteCredential,
		OccurredAt: dependencies.now(), Run: &run, Subject: request.Subject, Lineage: request.Lineage,
		RequestID: request.RequestID, Actor: request.Actor, Intent: &intent, OperatorRetryAllowed: true,
	}

	rawPath := filepath.Join(directory, "envelope-raw.json")
	if err := action.WriteWorkerEnvelope(rawPath, envelope); err != nil {
		t.Fatalf("write envelope: %v", err)
	}

	encoded, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatalf("read raw envelope: %v", err)
	}

	if err := executeWorkerCommand(t, dependencies, "action", "normalize-apply", "--request", requestPath,
		"--work-dir", directory, "--step-outcome", "success"); err != nil {
		t.Fatalf("action normalize-apply: %v", err)
	}

	normalized, err := os.ReadFile(filepath.Join(directory, "envelope.json"))
	if err != nil || !bytes.Equal(normalized, encoded) {
		t.Fatalf("normalized envelope differs from the bound apply result: %v", err)
	}
}

func TestActionPlanUsesActionsRepositoryAndRejectsInvalidOverride(t *testing.T) {
	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)

	for _, tc := range []struct {
		env  string
		want string
	}{
		{env: "owner/controller", want: "owner/controller"},
		{env: "", want: "clwsgruk/snapforge"},
	} {
		t.Setenv("GITHUB_REPOSITORY", tc.env)

		cmd := newActionPlanCommand(dependencies)
		if got := cmd.Flags().Lookup("controller-repository").DefValue; got != tc.want {
			t.Errorf("GITHUB_REPOSITORY=%q gives controller %q, want %q", tc.env, got, tc.want)
		}
	}

	err := executeWorkerCommand(t, dependencies, "action", "plan-apply", "--request", filepath.Join(t.TempDir(), "request.json"),
		"--operation-id", "op-apply-req-action", "--controller-repository", "bad controller")
	if !errors.Is(err, errActionController) {
		t.Errorf("action plan with invalid controller = %v, want %v", err, errActionController)
	}
}

func TestDirectActionRequiresBothOperatorIdentities(t *testing.T) {
	t.Setenv("GITHUB_REPOSITORY", "clwsgruk/snapforge")
	t.Setenv("GITHUB_RUN_ID", "1042")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("GITHUB_WORKFLOW_REF", "clwsgruk/snapforge/.github/workflows/decision.yml@refs/heads/gha")
	t.Setenv("GITHUB_ACTOR", operation.OperatorBot)
	t.Setenv("GITHUB_TRIGGERING_ACTOR", "a-human")

	if _, err := directActionRun(false); !errors.Is(err, errDirectActionRun) {
		t.Fatalf("human-triggered operator decision = %v", err)
	}

	t.Setenv("GITHUB_TRIGGERING_ACTOR", operation.OperatorBot)

	if _, err := directActionRun(false); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GITHUB_WORKFLOW_REF", "clwsgruk/snapforge/.github/workflows/monitor.yaml@refs/heads/gha")

	if _, err := directActionRun(false); !errors.Is(err, errDirectActionRun) {
		t.Fatalf("monitor entered operator-only path: %v", err)
	}

	if _, err := directActionRun(true); err != nil {
		t.Fatal(err)
	}
}
