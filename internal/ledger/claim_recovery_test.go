package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type claimJobFixture struct {
	status, conclusion    string
	jobName, stepName     string
	rerunOnReload         bool
	latestReads, jobReads int
}

func (f *claimJobFixture) Get(_ context.Context, path string, target any) error {
	var payload string

	switch {
	case strings.Contains(path, "/attempts/1/jobs?"):
		f.jobReads++

		payload = `{"total_count":0,"jobs":[]}`
		if f.jobName != "" {
			payload = fmt.Sprintf(`{"total_count":1,"jobs":[{"id":202,"run_id":42,"name":%q,"status":"completed",
				"conclusion":"failure","started_at":"2026-11-30T11:00:00Z","completed_at":"2026-11-30T11:01:00Z",
				"steps":[{"name":%q,"conclusion":"success"}]}]}`, f.jobName, f.stepName)
		}
	default:
		f.latestReads++

		attempt, status := 1, f.status
		if f.rerunOnReload && f.latestReads == 2 {
			attempt, status = 2, "queued"
		}

		payload = fmt.Sprintf(`{"id":42,"run_attempt":%d,"path":".github/workflows/monitor.yaml","status":%q,"conclusion":%q,
			"head_branch":"main","head_repository":{"full_name":"clwsgruk/snapforge"},"head_sha":%q,
			"updated_at":"2026-11-30T11:01:00Z"}`, attempt, status, f.conclusion, strings.Repeat("a", 40))
	}

	return json.Unmarshal([]byte(payload), target)
}

func TestClaimRecoveryLeavesActiveAndNewerAttemptsAlone(t *testing.T) {
	for _, status := range []string{"in_progress", "queued", "completed"} {
		t.Run(status, func(t *testing.T) {
			dashboard, recorder := claimRecoveryFixture(operation.KindApply)
			reader := &claimJobFixture{status: status, conclusion: "failure", rerunOnReload: true}

			result, err := inspectClaims(t.Context(), reader, dashboard, recorder)
			if err != nil || result.Outstanding != 1 || result.Awaiting != 1 || len(result.Events) != 0 {
				t.Fatalf("lookup = %+v, %v", result, err)
			}

			if status != "completed" && reader.jobReads != 0 {
				t.Fatalf("read jobs for %s run", status)
			}
		})
	}
}

func TestRecoveredClaimDistinguishesJobAndResultEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, job, step, detail string
		kind                    operation.Kind
		want                    operation.Outcome
	}{
		{"missing job", "", "", "without the expected job", operation.KindApply, operation.OutcomeUnknown},
		{"uncertain write", "Effect [op-reserved]", "", "target effect may have occurred", operation.KindApply, operation.OutcomeUnknown},
		{"missing publication", "Repair [op-reserved]", "Upload candidate evidence", "publication is unconfirmed", operation.KindRepair, operation.OutcomeUnknown},
		{"lost worker result", "Repair [op-reserved]", "", "without a retained result", operation.KindRepair, operation.OutcomeInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, recorder := claimRecoveryFixture(tc.kind)
			reader := &claimJobFixture{status: "completed", conclusion: "failure", jobName: tc.job, stepName: tc.step}

			result, err := inspectClaims(t.Context(), reader, dashboard, recorder)
			if err != nil || len(result.Events) != 1 {
				t.Fatalf("lookup = %+v, %v", result, err)
			}

			event := result.Events[0]
			if event.Outcome != tc.want || !strings.Contains(event.Reason, tc.detail) || (event.Run.JobID > 0) != (tc.job != "") {
				t.Fatalf("recovered event = %+v", event)
			}
		})
	}
}

func claimRecoveryFixture(kind operation.Kind) (databranch.Dashboard, operation.Run) {
	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	recorder := operation.Run{Repository: directRepo, Workflow: operation.MaintenanceWorkflow, ID: 99, Attempt: 1}
	item := databranch.Operation{
		ID: "op-reserved", Kind: kind, Status: operation.StatusPending,
		Owner: &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"}, CreatedAt: testPublishTime,
	}

	return databranch.Dashboard{Operations: []databranch.Operation{item}}, recorder
}

func TestClaimRecoveryWillNotReplaceAcceptedWorkerResult(t *testing.T) {
	dashboard, recorder := claimRecoveryFixture(operation.KindRepair)
	reader := &claimJobFixture{status: "completed", conclusion: "failure", jobName: "Repair [op-reserved]"}

	inspection, err := inspectClaims(t.Context(), reader, dashboard, recorder)
	if err != nil || len(inspection.Events) != 1 {
		t.Fatalf("inspection = %+v, %v", inspection, err)
	}

	event := inspection.Events[0]
	item := dashboard.Operations[0]
	item.Status, item.Outcome = operation.StatusFailed, operation.OutcomeProviderUnavailable

	if ownedRecoveryMatches(item, event, recorder) {
		t.Fatal("recovery matched an already terminal repair")
	}

	late := event
	late.RecordedBy = nil
	late.RecoveryPhase = ""
	late.Outcome = operation.OutcomeProviderUnavailable

	newer := *event.Run
	newer.Attempt++

	record := databranch.OperationRecord{Operation: item, TerminalRecovery: &newer}
	if !supersedesRecovery(record, late) {
		t.Fatal("provisional recovery protected against a late worker result")
	}
}

func TestProtectedRecoveryReplaysAcceptedRefUpdate(t *testing.T) {
	fake := newFakeGit()

	var jobName atomic.Value

	publisher := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/repos/" + directRepo + "/actions/runs/99/attempts/1":
			writeFakeJSON(w, map[string]any{
				"id": 99, "run_attempt": 1, "path": ".github/workflows/maintenance.yml", "event": "schedule", "created_at": testPublishTime,
				"head_branch": "main", "head_sha": strings.Repeat("a", 40), "head_repository": map[string]string{"full_name": directRepo},
				"actor": map[string]any{"login": "actor", "id": 3}, "triggering_actor": map[string]any{"login": "actor", "id": 3},
			})
		case "/repos/" + directRepo + "/actions/runs/42":
			writeFakeJSON(w, map[string]any{
				"id": 42, "run_attempt": 1, "path": ".github/workflows/monitor.yaml", "status": "completed", "conclusion": "failure",
				"head_branch": "main", "head_sha": strings.Repeat("a", 40), "head_repository": map[string]string{"full_name": directRepo},
				"updated_at": testPublishTime.Add(time.Minute),
			})
		case "/repos/" + directRepo + "/actions/runs/42/attempts/1/jobs":
			writeFakeJSON(w, map[string]any{"total_count": 1, "jobs": []map[string]any{{
				"id": 202, "run_id": 42, "name": jobName.Load(), "status": "completed", "conclusion": "failure",
				"started_at": testPublishTime, "completed_at": testPublishTime.Add(time.Minute),
			}}})
		default:
			return false
		}

		return true
	})

	collected := testPublishTime.Add(-time.Minute)
	event, files := directScanFixture(t, 42, 1, "snapcrafters/repository", collected)
	handoff := databranch.ResultHandoff{
		ArtifactID: 42, PayloadDigest: operation.PayloadDigest(files["envelope.json"]), OperationID: event.OperationID,
		Phase: databranch.PhaseScan, RunID: 42, RunAttempt: 1,
	}

	archive, err := readDirectArchive(encodeTestArchive(t, files), handoff, ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}

	head, err := publisher.API.currentHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := publisher.commitDirectResult(t.Context(), head, handoff, archive); err != nil {
		t.Fatal(err)
	}

	plan, err := publisher.PlanMonitor(t.Context(), 42, 1)
	if err != nil || len(plan.Repairs.Include) != 1 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}

	jobName.Store("Repair [" + plan.Repairs.Include[0].ID + "]")

	fake.ambiguousOnce = true

	first, err := publisher.RecoverClaims(t.Context(), 99, 1)
	if err != nil || len(first.EventIDs) != 1 || first.CommitSHA == "" {
		t.Fatalf("recovery = %+v, %v", first, err)
	}

	replay, err := publisher.RecoverClaims(t.Context(), 99, 1)
	if err != nil || len(replay.EventIDs) != 1 || replay.EventIDs[0] != first.EventIDs[0] || replay.CommitSHA != first.CommitSHA {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
}
