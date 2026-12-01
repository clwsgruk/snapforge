package action

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestAutomaticOutputUsesEnvelopeAttempt(t *testing.T) {
	_, request := applyFixture(operation.ActionRerun)
	request.Run.Workflow = operation.AutomaticEffectWorkflow
	request.Run.Attempt = 3

	event := result(request, operation.OutcomeSkippedNoWriteCredential, "target write credential unavailable", false)
	output := filepath.Join(t.TempDir(), "outputs")
	envelope := filepath.Join(t.TempDir(), "envelope.json")

	if err := WriteAutomaticOutput(event, "", envelope, output); err != nil {
		t.Fatalf("write automatic outcome: %v", err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read automatic outcome outputs: %v", err)
	}

	if !strings.Contains(string(data), "run-attempt=3\n") {
		t.Errorf("automatic outcome outputs = %q, want producer attempt 3", data)
	}
}

func TestAutomaticReentryReadsWithoutReissuingAnEffect(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	action := &dashboard.PendingActions[0]
	reservation := &dashboard.Operations[1]
	reservation.ID, reservation.RequestID = operation.AutomaticEffectIDs(action.Repository, action.FindingID)
	reservation.Status = operation.StatusRunning
	action.State, action.Kind, action.RequestID = snapshot.ActionSubmitted, string(operation.ActionRerun), reservation.RequestID
	action.OperationID = "op-scan-114"
	reservation.Lineage.ParentOperationID = action.OperationID

	run := request.Run
	run.Workflow = operation.AutomaticEffectWorkflow
	reservation.Phases[0] = snapshot.Phase{Run: run, Status: snapshot.PhaseInProgress}
	binding := operation.AutomaticEffectBinding{
		OperationID: reservation.ID, RequestID: reservation.RequestID, Subject: reservation.Subject, Lineage: reservation.Lineage,
		IntentDigest: reservation.Intent.Digest(),
	}
	target := &fakeTarget{runAttempt: 2, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}
	run.Attempt++

	envelope, err := ExecuteAutomatic(t.Context(), dashboard, binding, run, time.Now(), target, false)
	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil || hasWriteCall(target.calls) {
		t.Fatalf("automatic re-entry = %+v, calls=%+v, error=%v", envelope, target.calls, err)
	}

	target.runAttempt = 1
	target.calls = nil
	run.Attempt--

	if _, err := ExecuteAutomatic(t.Context(), dashboard, binding, run, time.Now(), target, true); err == nil || hasWriteCall(target.calls) {
		t.Fatalf("unobserved effect re-entry = %v, calls=%+v", err, target.calls)
	}
}

func TestAutomaticInitialEffectRequiresCurrentObservationAndPAT(t *testing.T) {
	dashboard, request := applyFixture(operation.ActionRerun)
	action := &dashboard.PendingActions[0]
	reservation := &dashboard.Operations[1]
	reservation.ID, reservation.RequestID = operation.AutomaticEffectIDs(action.Repository, action.FindingID)
	reservation.Status = operation.StatusRunning
	action.State, action.Kind, action.RequestID = snapshot.ActionSubmitted, string(operation.ActionRerun), reservation.RequestID
	action.OperationID = "op-scan-114"
	reservation.Lineage.ParentOperationID = action.OperationID

	run := request.Run
	run.Workflow = operation.AutomaticEffectWorkflow
	reservation.Phases[0] = snapshot.Phase{Run: run, Status: snapshot.PhaseInProgress}
	binding := operation.AutomaticEffectBinding{
		OperationID: reservation.ID, RequestID: reservation.RequestID, Subject: reservation.Subject, Lineage: reservation.Lineage,
		IntentDigest: reservation.Intent.Digest(),
	}
	now := time.Now().UTC()
	target := &fakeTarget{runAttempt: 1, headSHA: strings.Repeat("a", 40), status: "completed", conclusion: "failure"}

	stale, err := ExecuteAutomatic(t.Context(), dashboard, binding, run, now, target, false)
	if err != nil || stale.Outcome != operation.OutcomeStaleBinding || len(target.calls) != 0 {
		t.Fatalf("stale automatic effect = %+v, calls=%+v, error=%v", stale, target.calls, err)
	}

	dashboard.LastScan = &snapshot.Scan{ID: "scan-114", OperationID: action.OperationID, Status: snapshot.ScanComplete}
	dashboard.Coverage = []snapshot.RepositoryCoverage{{Repository: action.Repository, ScanID: dashboard.LastScan.ID, CollectedAt: now}}
	dashboard.Findings = []observation.Finding{{
		Repository: action.Repository, ID: action.FindingID, Kind: "failed-run", Status: observation.FindingOpen, LastSeenAt: now,
		SourceURL: "https://github.com/snapcrafters/example/actions/runs/99/attempts/1",
	}}
	dashboard.Classifications = []observation.Classification{{
		ID: "classification-one", Repository: action.Repository, FindingID: action.FindingID, CreatedAt: now,
		Disposition: observation.Transient, Authoritative: true,
	}}
	dashboard.Observations.FailedRuns = []observation.WorkflowRun{{
		Repository: action.Repository, ID: action.Effect.Run.ID, HeadSHA: action.Effect.HeadSHA, Attempt: 1,
	}}

	admitted, err := ExecuteAutomatic(t.Context(), dashboard, binding, run, now, target, false)
	if err != nil || admitted.Outcome != operation.OutcomeCompleted || admitted.Receipt == nil ||
		len(target.calls) != 2 || target.calls[1].path != "repos/snapcrafters/example/actions/runs/99/rerun-failed-jobs" {
		t.Fatalf("admitted automatic effect = %+v, calls=%+v, error=%v", admitted, target.calls, err)
	}

	skip, err := ExecuteAutomatic(t.Context(), dashboard, binding, run, now, nil, false)
	if err != nil || skip.Outcome != operation.OutcomeSkippedNoWriteCredential || skip.Receipt != nil {
		t.Fatalf("automatic effect without PAT = %+v, error=%v", skip, err)
	}
}

func TestAutomaticFYIRoutesAfterCooldownFromExactScan(t *testing.T) {
	dashboard, _ := applyFixture(operation.ActionNotify)
	action := &dashboard.PendingActions[0]
	reservation := &dashboard.Operations[1]
	reservation.ID, reservation.RequestID = operation.AutomaticEffectIDs(action.Repository, action.FindingID)
	action.State, action.Kind, action.RequestID = snapshot.ActionSubmitted, string(operation.ActionNotify), reservation.RequestID
	action.OperationID = "op-scan-114"
	action.Effect = &snapshot.EffectBinding{IssueNumber: 42, IssueKind: "pull-request"}
	reservation.Lineage.ParentOperationID = action.OperationID
	reservation.Phases = nil

	scan := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: 114, Attempt: 2}
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	dashboard.LastScan = &snapshot.Scan{ID: "scan-114", OperationID: action.OperationID, Status: snapshot.ScanComplete, Run: scan}
	dashboard.Coverage = []snapshot.RepositoryCoverage{{Repository: action.Repository, ScanID: dashboard.LastScan.ID, CollectedAt: now}}
	dashboard.Findings = []observation.Finding{{
		Repository: action.Repository, ID: action.FindingID, Kind: "pull-request", Status: observation.FindingOpen, LastSeenAt: now,
		SourceURL: "https://github.com/snapcrafters/example/pull/42",
	}}
	dashboard.Observations.PullRequests = []observation.PullRequest{{
		Repository: action.Repository, Number: 42, URL: dashboard.Findings[0].SourceURL,
	}}

	router := &fakeAutomaticRouter{createdAt: now.Add(-23 * time.Hour)}
	older := scan
	older.Attempt--

	count, err := RouteAutomatic(t.Context(), router, dashboard, older, now)
	if err != nil || count != 0 || router.readPath != "" {
		t.Fatalf("old scan dispatched %d effects, read_path=%q, error=%v", count, router.readPath, err)
	}

	count, err = RouteAutomatic(t.Context(), router, dashboard, scan, now)
	if err != nil || count != 0 || router.readPath != "repos/snapcrafters/example/issues/42" {
		t.Fatalf("cooldown dispatched %d effects, read_path=%q, error=%v", count, router.readPath, err)
	}

	count, err = RouteAutomatic(t.Context(), router, dashboard, scan, now.Add(time.Hour))
	if err != nil || count != 1 || router.repository != scan.Repository || router.workflow != operation.AutomaticEffectWorkflow ||
		router.ref != "gha" || router.inputs["operation_id"] != reservation.ID {
		t.Fatalf("eligible FYI dispatched %d effects, details=%+v, error=%v", count, router, err)
	}

	binding, err := operation.ParseAutomaticEffectRunName(router.inputs["run_name"])
	if err != nil || binding.IntentDigest != reservation.Intent.Digest() || binding.RequestID != reservation.RequestID {
		t.Fatalf("FYI dispatch binding = %+v, error=%v", binding, err)
	}
}

type fakeAutomaticRouter struct {
	createdAt                           time.Time
	readPath, repository, workflow, ref string
	inputs                              map[string]string
}

func (r *fakeAutomaticRouter) Get(_ context.Context, path string, out any) error {
	r.readPath = path

	data, err := json.Marshal(map[string]time.Time{"created_at": r.createdAt})
	if err != nil {
		return err
	}

	return json.Unmarshal(data, out)
}

func (r *fakeAutomaticRouter) DispatchWorkflow(_ context.Context, repository, workflow, ref string, inputs map[string]string) error {
	r.repository, r.workflow, r.ref, r.inputs = repository, workflow, ref, inputs

	return nil
}
