package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

var (
	sweepTestTime       = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	errFakeSweepRequest = errors.New("unexpected fake sweep request")
)

type fakeSweepGitHub struct {
	dashboard snapshot.Dashboard
	listed    []actionsRun
	runs      map[int64]map[int]actionsRun
	requests  []string
	listPages func(workflow string, page int) []actionsRun
	failures  map[string]error
}

func (f *fakeSweepGitHub) Get(_ context.Context, endpoint string, target any) error {
	f.requests = append(f.requests, endpoint)

	path, _, _ := strings.Cut(endpoint, "?")
	if err := f.failures[path]; err != nil {
		return err
	}

	if endpoint == "repos/clwsgruk/snapforge/git/ref/heads/data" {
		return assignSweepResponse(target, map[string]any{"object": map[string]any{"type": "commit", "sha": strings.Repeat("a", 40)}})
	}

	const workflowPrefix = "repos/clwsgruk/snapforge/actions/workflows/"
	if after, ok := strings.CutPrefix(endpoint, workflowPrefix); ok {
		path, rawQuery, _ := strings.Cut(after, "?")
		query, err := url.ParseQuery(rawQuery)

		page, pageErr := strconv.Atoi(query.Get("page"))
		if err != nil || pageErr != nil || query.Get("branch") != "gha" || query.Get("per_page") != "100" {
			return fmt.Errorf("%w: run-list query %q", errFakeSweepRequest, endpoint)
		}

		if f.listPages != nil {
			return assignSweepResponse(target, map[string]any{"workflow_runs": f.listPages(strings.TrimSuffix(path, "/runs"), page)})
		}

		if page != 1 {
			return fmt.Errorf("%w: run-list page %d", errFakeSweepRequest, page)
		}

		return assignSweepResponse(target, map[string]any{"workflow_runs": f.listed})
	}

	const prefix = "repos/clwsgruk/snapforge/actions/runs/"
	if !strings.HasPrefix(endpoint, prefix) {
		return fmt.Errorf("%w: endpoint %q", errFakeSweepRequest, endpoint)
	}

	parts := strings.Split(strings.TrimPrefix(endpoint, prefix), "/")

	runID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return err
	}

	attempts := f.runs[runID]
	attempt := 0

	if len(parts) == 3 && parts[1] == "attempts" {
		attempt, err = strconv.Atoi(parts[2])
		if err != nil {
			return err
		}
	}

	if attempt == 0 {
		for candidate := range attempts {
			attempt = max(attempt, candidate)
		}
	}

	run, ok := attempts[attempt]
	if !ok {
		return fmt.Errorf("%w: run %d attempt %d not found", errFakeSweepRequest, runID, attempt)
	}

	return assignSweepResponse(target, run)
}

func (f *fakeSweepGitHub) RawContents(_ context.Context, repository, path, sha string) ([]byte, error) {
	if repository != "clwsgruk/snapforge" || path != "dashboard.json" || sha != strings.Repeat("a", 40) {
		return nil, fmt.Errorf("%w: contents %s %s %s", errFakeSweepRequest, repository, path, sha)
	}

	return f.dashboard.Encode()
}

func assignSweepResponse(target, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func sweepDashboard(operations ...snapshot.Operation) snapshot.Dashboard {
	return snapshot.Dashboard{
		SchemaVersion: snapshot.DashboardSchemaVersion, GeneratedAt: sweepTestTime, ApplicationVersion: "test",
		Schedule: snapshot.MonitorSchedule(), Observations: snapshot.EmptySnapshot(), Operations: operations,
		Settings: map[string]json.RawMessage{},
	}
}

func sweepOperation(status operation.Status) snapshot.Operation {
	return snapshot.Operation{
		ID: "op-repair-42", Kind: operation.KindRepair, Status: status, CreatedAt: sweepTestTime.Add(-time.Hour),
		UpdatedAt: sweepTestTime.Add(-time.Hour), Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-1"},
		Budget: &snapshot.RepairBudget{MaxIterations: 3, UsedIterations: 1}, Phases: []snapshot.Phase{},
	}
}

func sweepRun(attempt int, status, conclusion string) actionsRun {
	return actionsRun{
		ID: 42, Attempt: attempt, Path: ".github/workflows/repair.yml", Status: status, Conclusion: conclusion,
		DisplayTitle: "snapforge:repair:op=op-repair-42;repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=2;request=-",
		CreatedAt:    sweepTestTime.Add(-time.Hour), UpdatedAt: sweepTestTime,
	}
}

func sweepRecorder() operation.Run {
	return operation.Run{Repository: "clwsgruk/snapforge", Workflow: "sweep.yml", ID: 99, Attempt: 1}
}

func TestSweepRecoversCancelledPendingOperationFromRunName(t *testing.T) {
	t.Parallel()

	op := sweepOperation(operation.StatusPending)
	run := sweepRun(1, "completed", "cancelled")
	client := &fakeSweepGitHub{
		dashboard: sweepDashboard(op), listed: []actionsRun{run}, runs: map[int64]map[int]actionsRun{42: {1: run}},
	}

	result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{
		Repository: "clwsgruk/snapforge", Recorder: sweepRecorder(),
	})
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}

	if len(result.Events) != 1 || result.Outstanding != 1 || result.Awaiting != 0 {
		t.Fatalf("Sweep() = %+v", result)
	}

	event := result.Events[0]
	if event.Outcome != operation.OutcomeCancelled || event.Status != operation.StatusCancelled || event.Run.ID != 42 ||
		event.RecordedBy.ID != 99 || event.RepairIteration != 2 || !strings.Contains(event.Reason, "actions/runs/42/attempts/1") {
		t.Fatalf("recovered event = %+v", event)
	}
}

func TestSweepMapsCompletedRunOutcomes(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name       string
		status     string
		conclusion string
		created    time.Time
		want       operation.Outcome
		recover    bool
	}{
		{name: "failure is interrupted", status: "completed", conclusion: "failure", created: sweepTestTime.Add(-time.Hour), want: operation.OutcomeInterrupted, recover: true},
		{name: "timeout", status: "completed", conclusion: "timed_out", created: sweepTestTime.Add(-time.Hour), want: operation.OutcomeTimedOut, recover: true},
		{name: "success without an event is unknown", status: "completed", conclusion: "success", created: sweepTestTime.Add(-time.Hour), want: operation.OutcomeUnknown, recover: true},
		{name: "active run remains pending", status: "in_progress", created: sweepTestTime.Add(-time.Hour), recover: false},
		{name: "long-running active run remains pending", status: "in_progress", created: sweepTestTime.Add(-8 * time.Hour), recover: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			op := sweepOperation(operation.StatusRunning)
			run := sweepRun(1, test.status, test.conclusion)
			run.CreatedAt = test.created
			op.Phases = []snapshot.Phase{{Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1}}}
			client := &fakeSweepGitHub{dashboard: sweepDashboard(op), listed: []actionsRun{run}, runs: map[int64]map[int]actionsRun{42: {1: run}}}

			result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{Repository: "clwsgruk/snapforge", Recorder: sweepRecorder()})
			if err != nil {
				t.Fatalf("Sweep(): %v", err)
			}

			if len(result.Events) != 0 && !test.recover {
				t.Fatalf("active attempt was recovered: %+v", result.Events)
			}

			if test.recover && (len(result.Events) != 1 || result.Events[0].Outcome != test.want) {
				t.Fatalf("events = %+v, want %s", result.Events, test.want)
			}
		})
	}
}

func TestSweepDoesNotCloseAnOperationWithANewerActiveAttempt(t *testing.T) {
	t.Parallel()

	first := sweepRun(1, "completed", "cancelled")
	second := sweepRun(2, "in_progress", "")
	op := sweepOperation(operation.StatusRunning)
	client := &fakeSweepGitHub{
		dashboard: sweepDashboard(op), listed: []actionsRun{second}, runs: map[int64]map[int]actionsRun{42: {1: first, 2: second}},
	}

	result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{Repository: "clwsgruk/snapforge", Recorder: sweepRecorder()})
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}

	if len(result.Events) != 0 || result.Awaiting != 1 {
		t.Fatalf("older cancelled attempt closed a rerun: %+v", result)
	}
}

func TestSweepLeavesPendingOperationWithoutRunAwaitingReconciliation(t *testing.T) {
	t.Parallel()

	client := &fakeSweepGitHub{dashboard: sweepDashboard(sweepOperation(operation.StatusPending)), runs: map[int64]map[int]actionsRun{}}

	result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{Repository: "clwsgruk/snapforge", Recorder: sweepRecorder()})
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}

	if len(result.Events) != 0 || result.Awaiting != 1 {
		t.Fatalf("pending operation without a run = %+v", result)
	}
}

func TestRunNameRecoveryInputValidation(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 1<<53))
		operationID := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,30}`, true))

		run := actionsRun{ID: runID, Path: ".github/workflows/repair.yml", DisplayTitle: "snapforge:repair:op=" + operationID + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=2;request=-"}
		if got := operationIDForRun(run); got != operationID {
			ht.Fatalf("operationIDForRun() = %q, want %q", got, operationID)
		}

		mutation := hegel.Draw(ht, hegel.SampledFrom([]func(*actionsRun){
			func(run *actionsRun) {
				run.DisplayTitle = "snapforge:repair:repo=snapcrafters/example;op=" + operationID
			},
			func(run *actionsRun) { run.DisplayTitle = strings.Replace(run.DisplayTitle, ";repo=", ";finding=", 1) },
			func(run *actionsRun) {
				run.DisplayTitle = "snapforge:apply:op=" + operationID + ";repo=snapcrafters/example"
			},
			func(run *actionsRun) { run.Path = ".github/workflows/untrusted.yml" },
		}))
		mutation(&run)

		if got := operationIDForRun(run); got != "" {
			ht.Fatalf("mutated run name produced operation %q", got)
		}
	})
}

func TestSweepCapsDiscoveryButRecoversKnownAndListedRuns(t *testing.T) {
	t.Parallel()

	known := sweepOperation(operation.StatusRunning)
	known.CreatedAt = sweepTestTime.Add(-30 * 24 * time.Hour)
	known.UpdatedAt = known.CreatedAt
	known.Phases = []snapshot.Phase{{Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1}}}
	knownRun := sweepRun(1, "completed", "timed_out")
	knownRun.CreatedAt, knownRun.UpdatedAt = known.CreatedAt, known.CreatedAt.Add(time.Hour)

	pending := sweepOperation(operation.StatusPending)
	pending.ID, pending.Kind, pending.Budget = "op-measure-43", operation.KindMeasure, nil
	pending.Subject = operation.Subject{}
	pending.CreatedAt = sweepTestTime.Add(-20 * 24 * time.Hour)
	pending.UpdatedAt = pending.CreatedAt
	listedRun := actionsRun{
		ID: 43, Attempt: 1, Path: ".github/workflows/measure.yml", Status: "completed", Conclusion: "failure",
		CreatedAt: sweepTestTime.Add(-time.Hour), UpdatedAt: sweepTestTime,
	}

	client := &fakeSweepGitHub{
		dashboard: sweepDashboard(known, pending),
		runs:      map[int64]map[int]actionsRun{42: {1: knownRun}, 43: {1: listedRun}},
		listPages: func(workflow string, page int) []actionsRun {
			if workflow != "measure.yml" {
				t.Fatalf("unexpected workflow discovery: %s", workflow)
			}

			runs := make([]actionsRun, 100)
			if page == maxRunListPages {
				runs[99] = listedRun
			}

			return runs
		},
	}

	result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{
		Repository: "clwsgruk/snapforge", Recorder: sweepRecorder(), Lookback: 60 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}

	if len(result.Events) != 2 || result.Awaiting != 0 || !slices.Equal(result.TruncatedWorkflows, []string{"measure.yml"}) {
		t.Fatalf("Sweep() with full per-workflow page limit = %+v", result)
	}

	var listCount int

	for _, endpoint := range client.requests {
		if _, query, ok := strings.Cut(endpoint, "/actions/workflows/measure.yml/runs?"); ok {
			listCount++
			parsed, _ := url.ParseQuery(query)

			wantCutoff := ">=" + sweepTestTime.Add(-defaultLookback).Format(time.RFC3339)
			if parsed.Get("created") != wantCutoff {
				t.Fatalf("discovery cutoff = %q, want %q", parsed.Get("created"), wantCutoff)
			}
		}
	}

	if listCount != maxRunListPages {
		t.Fatalf("sweep listed %d pages, want %d", listCount, maxRunListPages)
	}
}

func TestSweepMissingOrMismatchedMetadataLeavesOnlyAffectedOperationAwaiting(t *testing.T) {
	t.Parallel()

	const (
		repo        = "clwsgruk/snapforge"
		runEndpoint = "repos/" + repo + "/actions/runs/42"
	)

	for _, test := range []struct {
		name            string
		missingEndpoint string
		mismatchPath    string
		mismatchTitle   bool
		undispatched    bool
	}{
		{name: "missing workflow", missingEndpoint: "repos/" + repo + "/actions/workflows/decision.yml/runs", undispatched: true},
		{name: "deleted run", missingEndpoint: runEndpoint},
		{name: "missing exact attempt", missingEndpoint: runEndpoint + "/attempts/1"},
		{name: "wrong workflow", mismatchPath: ".github/workflows/apply.yml"},
		{name: "wrong operation title", mismatchTitle: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			old := sweepOperation(operation.StatusRunning)
			old.CreatedAt = sweepTestTime.Add(-12 * time.Hour)
			old.UpdatedAt = old.CreatedAt
			old.Phases = []snapshot.Phase{{Run: operation.Run{Repository: repo, Workflow: "repair.yml", ID: 42, Attempt: 1}}}
			affected := old.ID

			if test.undispatched {
				old.ID, old.Kind, old.Status, old.Budget, old.Phases = "op-decision-42", operation.KindDecision, operation.StatusPending, nil, nil
				affected = "decision.yml"
			}

			newer := sweepOperation(operation.StatusRunning)
			newer.ID = "op-repair-43"
			newer.Phases = []snapshot.Phase{{Run: operation.Run{Repository: repo, Workflow: "repair.yml", ID: 43, Attempt: 1}}}
			good := sweepRun(1, "completed", "cancelled")
			good.ID = 43
			good.DisplayTitle = strings.Replace(good.DisplayTitle, "op-repair-42", newer.ID, 1)

			bad := sweepRun(1, "completed", "failure")
			if test.mismatchPath != "" {
				bad.Path = test.mismatchPath
			}

			if test.mismatchTitle {
				bad.DisplayTitle = strings.Replace(bad.DisplayTitle, "op-repair-42", "op-other", 1)
			}

			client := &fakeSweepGitHub{dashboard: sweepDashboard(old, newer), runs: map[int64]map[int]actionsRun{
				42: {1: bad},
				43: {1: good},
			}}
			if test.missingEndpoint != "" {
				client.failures = map[string]error{test.missingEndpoint: &api.HTTPError{
					StatusCode: http.StatusNotFound,
					Message:    "GITHUB_TOKEN=secret-should-never-be-printed",
				}}
			}

			result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{
				Repository: repo, Recorder: sweepRecorder(),
			})
			if err != nil {
				t.Fatalf("Sweep(): %v", err)
			}

			if result.Outstanding != 2 || result.Awaiting != 1 || len(result.Events) != 1 ||
				result.Events[0].OperationID != newer.ID || result.Events[0].Outcome != operation.OutcomeCancelled {
				t.Fatalf("unrelated lost run was not recovered: %+v", result)
			}

			if result.LookupIssues != 1 || !slices.Equal(result.LookupDiagnostics, []string{affected}) {
				t.Fatalf("metadata diagnostics = %d, %v", result.LookupIssues, result.LookupDiagnostics)
			}
		})
	}
}

func TestSweepReconcilesReservedApplyFromDecisionRun(t *testing.T) {
	t.Parallel()

	run := sweepRun(1, "completed", "cancelled")
	run.Path = ".github/workflows/decision.yml"
	run.DisplayTitle = "snapforge:decision:op=op-decision-request-one;repo=snapcrafters/example;finding=-;proposal=-;action=-;request=request-one;parent=-;retry=-;actor=jnsgruk;intent=" + strings.Repeat("a", 43)
	op := sweepOperation(operation.StatusPending)
	op.ID, op.Kind, op.RequestID, op.Budget = "op-apply-request-one", operation.KindApply, "request-one", nil
	op.Phases = []snapshot.Phase{{
		Name: "apply", Job: "decision.yml", Status: snapshot.PhaseQueued,
		Run: operation.Run{Repository: sweepRecorder().Repository, Workflow: "decision.yml", ID: run.ID, Attempt: run.Attempt},
	}}
	client := &fakeSweepGitHub{dashboard: sweepDashboard(op), runs: map[int64]map[int]actionsRun{42: {1: run}}}

	result, err := NewSweeper(client, func() time.Time { return sweepTestTime }).Sweep(t.Context(), SweepRequest{
		Repository: "clwsgruk/snapforge", Recorder: sweepRecorder(),
	})
	if err != nil {
		t.Fatalf("Sweep(): %v", err)
	}

	if len(result.Events) != 1 || result.Awaiting != 0 {
		t.Fatalf("Sweep(): %+v", result)
	}

	event := result.Events[0]
	if event.OperationID != op.ID || event.Kind != operation.KindApply || event.Run.Workflow != "decision.yml" || event.Outcome != operation.OutcomeCancelled {
		t.Fatalf("recovered effect = %+v", event)
	}
}

func TestSweepRecoversOnlyTheAdmittedAutomaticEffectAttempt(t *testing.T) {
	op := sweepOperation(operation.StatusRunning)
	op.Kind = operation.KindApply
	op.Budget = nil
	op.Subject.ActionID = "action-rerun"
	op.ID, op.RequestID = operation.AutomaticEffectIDs(op.Subject.Repository, op.Subject.FindingID)
	op.Lineage.ParentOperationID = "op-scan-17"
	intent := operation.NewIntent(operation.ActionRerun, op.Subject.ActionID, "binding-one", "")
	op.Intent = &intent

	binding := operation.AutomaticEffectBinding{
		OperationID: op.ID, RequestID: op.RequestID, Subject: op.Subject, Lineage: op.Lineage, IntentDigest: intent.Digest(),
	}

	title, err := binding.RunName()
	if err != nil {
		t.Fatalf("automatic title: %v", err)
	}

	first := sweepRun(1, "completed", "failure")
	first.Path, first.DisplayTitle = ".github/workflows/auto-apply.yml", title
	newer := first
	newer.Attempt, newer.Status, newer.Conclusion = 2, "in_progress", ""
	admitted := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.AutomaticEffectWorkflow, ID: first.ID, Attempt: first.Attempt}
	op.Phases = []snapshot.Phase{{Status: snapshot.PhaseInProgress, Run: admitted}}

	github := &fakeSweepGitHub{runs: map[int64]map[int]actionsRun{first.ID: {1: first, 2: newer}}}
	sweeper := &Sweeper{github: github}
	recorder := operation.Run{Repository: admitted.Repository, Workflow: "sweep.yml", ID: 70, Attempt: 1}

	event, err := sweeper.recoverOperation(t.Context(), recorder, op, nil)
	if err != nil || event.Run == nil || *event.Run != admitted || !event.IsRecovered() ||
		!slices.Equal(github.requests, []string{"repos/clwsgruk/snapforge/actions/runs/42/attempts/1"}) {
		t.Fatalf("automatic recovery = %+v, requests=%v, error=%v", event, github.requests, err)
	}
}
