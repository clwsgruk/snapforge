package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestApplyCommandWithoutPATRecordsSkip(t *testing.T) {
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	dashboard := ledger.EmptyDashboard("test", now)
	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"}
	lineage := operation.Lineage{ParentOperationID: "op-repair-one"}
	binding := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dashboard.PendingActions = []snapshot.PendingAction{{
		ID: "action-one", Repository: subject.Repository, FindingID: subject.FindingID, OperationID: lineage.ParentOperationID,
		State: snapshot.ActionPending, BindingHash: binding, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		Effect: &snapshot.EffectBinding{
			Run: &snapshot.TargetRun{Repository: subject.Repository, ID: 99, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
		},
	}}
	dashboard.Operations = []snapshot.Operation{{
		ID: "op-decision-req-skip", Kind: operation.KindDecision, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeApproved, Subject: subject, Lineage: lineage, RequestID: "req-skip",
		Phases: []snapshot.Phase{}, Receipts: []snapshot.Receipt{},
	}}
	dashboard.AllowedControls = []snapshot.Control{{
		Action: string(operation.ActionRerun), SubjectID: "action-one", BindingHash: binding, Enabled: true,
	}}

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatalf("encode dashboard: %v", err)
	}

	client := &decisionWorkerGitHub{dashboard: encoded}
	output := filepath.Join(t.TempDir(), "envelope.json")
	t.Setenv("GITHUB_TOKEN", "controller-token")
	t.Setenv("SNAPFORGE_TARGET_PAT", "")

	err = executeWorkerCommand(t, testWorkerDependencies(client, nil), "apply",
		"--operation-id=op-apply-req-skip", "--request-id=req-skip", "--action=rerun", "--subject-id=action-one",
		"--action-id=action-one", "--expected-binding="+binding, "--repository=snapcrafters/example",
		"--finding-id=finding-one", "--parent-operation-id=op-repair-one", "--run-id=43", "--output="+output)
	if err != nil {
		t.Fatalf("apply command: %v", err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read apply envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil {
		t.Fatalf("decode apply envelope: %v", err)
	}

	if envelope.Outcome != operation.OutcomeSkippedNoWriteCredential || envelope.Reason != "skipped: no write credential" {
		t.Fatalf("apply envelope = %+v", envelope)
	}
}
