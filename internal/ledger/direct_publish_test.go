package ledger

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const directRepo = "clwsgruk/snapforge"

func TestDirectScanReceiptSurvivesLostRefResponseAndArtifactExpiry(t *testing.T) {
	t.Parallel()

	repository, collected := "snapcrafters/repository", testPublishTime.Add(-time.Minute)
	event, files := directScanFixture(t, 42, 1, repository, collected)
	payload := append([]byte("  "), files["envelope.json"]...)
	files["envelope.json"] = payload
	handoff := databranch.ResultHandoff{ArtifactID: 7, PayloadDigest: fmt.Sprintf("sha256:%x", sha256.Sum256(payload)), OperationID: event.OperationID, Phase: databranch.PhaseScan, RunID: 42, RunAttempt: 1}
	artifact := encodeTestArchive(t, files)
	fake := newFakeGit()

	var downloads atomic.Int32

	publisher := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/repos/" + directRepo + "/actions/artifacts/7":
			writeFakeJSON(w, map[string]any{"id": 7, "workflow_run": map[string]int{"id": 42}})
		case "/repos/" + directRepo + "/actions/artifacts/7/zip":
			if downloads.Add(1) > 1 {
				w.WriteHeader(http.StatusGone)

				return true
			}

			_, _ = w.Write(artifact)
		default:
			return false
		}

		return true
	})

	fake.ambiguousOnce = true

	receipt, err := publisher.PublishResult(t.Context(), handoff)
	if err != nil || !receipt.Accepted || receipt.EventID != event.EventID || receipt.Outcome != operation.OutcomeCompleted || receipt.CommitSHA == "" {
		t.Fatalf("publication = %+v, %v", receipt, err)
	}

	replay, err := publisher.PublishResult(t.Context(), handoff)
	if err != nil || replay.CommitSHA != receipt.CommitSHA || downloads.Load() != 1 || fake.patchSuccess != 1 {
		t.Fatalf("replayed receipt = %+v, err=%v downloads=%d commits=%d", replay, err, downloads.Load(), fake.patchSuccess)
	}

	conflict := handoff

	conflict.ArtifactID++
	if _, err := publisher.PublishResult(t.Context(), conflict); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("reused handoff identity error = %v, want conflicting artifact", err)
	}

	state, err := publisher.API.Load(t.Context(), Head{CommitSHA: receipt.CommitSHA}, nil)
	if err != nil || state.Dashboard.LastScan == nil || state.Dashboard.LastScan.CompleteRepositories != 1 {
		t.Fatalf("load direct scan coverage: last=%+v err=%v", state.Dashboard.LastScan, err)
	}

	pinned := func(path string) ([]byte, error) {
		return publisher.API.fileAtPath(t.Context(), path, receipt.CommitSHA)
	}

	stored, repositories, err := databranch.ReadScanAttempt(*event.Run, operation.PayloadDigest(payload), pinned)
	if err != nil || stored.EventID != event.EventID || len(repositories) != 1 || repositories[0].Repository != repository {
		t.Fatalf("stored scan = %s, repos = %+v, err = %v", stored.EventID, repositories, err)
	}

	if stored.Actor != event.Actor || state.Dashboard.Audit[0].Actor == event.Actor {
		t.Fatalf("producer actor = %q, recorded actor = %q", stored.Actor, state.Dashboard.Audit[0].Actor)
	}
}

func TestDirectResultRejectsSwappedOperationPhaseAndAttempt(t *testing.T) {
	t.Parallel()

	repository, collected := "snapcrafters/repository", testPublishTime.Add(-time.Minute)
	event, files := directScanFixture(t, 42, 1, repository, collected)
	run := ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	handoff := databranch.ResultHandoff{
		ArtifactID: 7, PayloadDigest: operation.PayloadDigest(files["envelope.json"]), OperationID: event.OperationID,
		Phase: databranch.PhaseScan, RunID: 42, RunAttempt: 1,
	}
	archive := encodeTestArchive(t, files)

	for _, tc := range []struct {
		name string
		edit func(*databranch.ResultHandoff, *ActionsRun)
	}{
		{"sibling operation", func(h *databranch.ResultHandoff, _ *ActionsRun) { h.OperationID = "op-sibling" }},
		{"sibling phase", func(h *databranch.ResultHandoff, _ *ActionsRun) { h.Phase = databranch.PhaseClassify }},
		{"different producing attempt", func(_ *databranch.ResultHandoff, r *ActionsRun) { r.Attempt++ }},
		{"different digest", func(h *databranch.ResultHandoff, _ *ActionsRun) {
			h.PayloadDigest = operation.PayloadDigest([]byte("other"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handoff, run := handoff, run
			tc.edit(&handoff, &run)

			if _, err := readDirectArchive(archive, handoff, run); !errors.Is(err, ErrArtifactBinding) {
				t.Fatalf("readDirectArchive() error = %v", err)
			}
		})
	}

	files["unexpected.txt"] = nil
	if _, err := readDirectArchive(encodeTestArchive(t, files), handoff, run); !errors.Is(err, errArtifactShape) {
		t.Fatalf("unexpected member error = %v", err)
	}
}

func TestMonitorPlanDoesNotReassignExistingRepair(t *testing.T) {
	t.Parallel()

	repository, collected := "snapcrafters/repository", testPublishTime.Add(-time.Minute)
	fake := newFakeGit()
	publisher := directTestPublisher(t, fake, nil)

	for _, runID := range []int64{42, 43} {
		observedAt := collected.Add(time.Duration(runID-42) * time.Second)
		event, files := directScanFixture(t, runID, 1, repository, observedAt)
		handoff := databranch.ResultHandoff{
			ArtifactID: runID, PayloadDigest: operation.PayloadDigest(files["envelope.json"]), OperationID: event.OperationID,
			Phase: databranch.PhaseScan, RunID: runID, RunAttempt: 1,
		}
		run := ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: runID, Attempt: 1}

		archive, err := readDirectArchive(encodeTestArchive(t, files), handoff, run)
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

		if runID == 42 {
			raceDirectPlans(t, &publisher, fake, runID)

			continue
		}

		plan, err := publisher.PlanMonitor(t.Context(), runID, 1)
		if err != nil {
			t.Fatal(err)
		}

		if len(plan.Repairs.Include) != int(43-runID) || plan.AlreadyOwned != int(runID-42) {
			t.Errorf("plan for %d = %+v", runID, plan)
		}
	}
}

func raceDirectPlans(t *testing.T, publisher *Publisher, fake *fakeGit, runID int64) {
	t.Helper()

	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	fake.beforePatch = func() {
		arrived <- struct{}{}

		<-release
	}

	type result struct {
		plan databranch.MonitorPlan
		err  error
	}

	results := make(chan result, 2)

	for range 2 {
		go func() {
			plan, err := publisher.PlanMonitor(t.Context(), runID, 1)
			results <- result{plan: plan, err: err}
		}()
	}

	<-arrived
	<-arrived
	close(release)

	first, second := <-results, <-results
	fake.beforePatch = nil

	if first.err != nil || second.err != nil || first.plan.CommitSHA != second.plan.CommitSHA ||
		len(first.plan.Repairs.Include) != 1 || len(second.plan.Repairs.Include) != 1 ||
		first.plan.Repairs.Include[0] != second.plan.Repairs.Include[0] {
		t.Fatalf("competing plans did not return one claim: %+v %+v", first, second)
	}
}

func directScanFixture(t *testing.T, runID int64, attempt int, repository string, collected time.Time) (operation.Envelope, map[string][]byte) {
	t.Helper()

	finding := observation.Finding{
		ID: "finding-source-defect", Repository: repository, Kind: "failed-run", Status: observation.FindingOpen,
		FirstSeenAt: collected, LastSeenAt: collected, ObservationRef: "scan:fixture",
	}
	observationRef := fmt.Sprintf("scan-%d", runID)
	repositoryResult := operation.RepositoryScan{
		Repository: repository, Complete: true, Findings: []observation.Finding{finding},
		Observation: &observation.Observation{
			SchemaVersion: 3, CollectedAt: collected.UTC().Format(time.RFC3339), RepositorySource: "inventory",
			Repositories: []string{repository},
			FailedRuns:   []observation.WorkflowRun{{Repository: repository, ID: runID + 1000, Name: observationRef, Role: "build"}},
		},
	}
	repositoryResult.Classifications = []observation.Classification{{
		ID: "classification-" + observationRef, FindingID: finding.ID, Repository: repository,
		CreatedAt: collected, Authoritative: true, ClassifierID: "test-policy", Disposition: observation.NonTransient,
	}}

	ref, data, err := operation.EncodeScanRepository(repositoryResult, collected)
	if err != nil {
		t.Fatalf("encode repository file: %v", err)
	}

	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: runID, Attempt: attempt}
	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-scan-%d-%d", runID, attempt),
		OperationID: "op-" + observationRef, Kind: operation.KindScan, Run: &run, OccurredAt: collected,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		ScanResult: &operation.ScanResult{
			ID: observationRef, ExpectedRepositories: []string{repository}, Repositories: []operation.ScanRepositoryRef{ref},
			Inventory: operation.ScanInventory{
				FetchedAt: collected.Add(-time.Second),
				Source:    "https://github.com/snapcrafters", Digest: operation.PayloadDigest([]byte(repository)),
			},
		},
	}

	payload, err := operation.Encode(event)
	if err != nil {
		t.Fatalf("encode scan envelope: %v", err)
	}

	return event, map[string][]byte{"envelope.json": payload, ref.Path(): data}
}

func encodeTestArchive(t testing.TB, files map[string][]byte) []byte {
	t.Helper()

	var archive bytes.Buffer

	zipper := zip.NewWriter(&archive)
	for path, data := range files {
		member, err := zipper.Create(path)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := member.Write(data); err != nil {
			t.Fatal(err)
		}
	}

	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}

	return archive.Bytes()
}

func monitorRunMetadata(runID int64, attempt int) map[string]any {
	return map[string]any{
		"id": runID, "run_attempt": attempt, "path": ".github/workflows/" + operation.MonitorWorkflow,
		"event": "schedule", "created_at": testPublishTime, "head_branch": "main", "head_sha": strings.Repeat("a", 40),
		"head_repository":  map[string]string{"full_name": directRepo},
		"actor":            map[string]any{"login": "actor", "id": 3},
		"triggering_actor": map[string]any{"login": "actor", "id": 3},
	}
}

func TestPublishRequiresIndependentRunCoordinates(t *testing.T) {
	const run = "/repos/" + directRepo + "/actions/runs/42"

	for _, tc := range []struct {
		path, field string
	}{
		{run + "/attempts/2", "id"},
		{run + "/attempts/2", "run_attempt"},
		{run, "id"},
	} {
		for _, value := range []any{nil, 0, 43} {
			t.Run(fmt.Sprintf("%s/%s=%v", tc.path, tc.field, value), func(t *testing.T) {
				fake := newFakeGit()
				publisher := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
					if strings.Contains(r.URL.Path, "/actions/artifacts/") || r.Method == http.MethodPatch {
						t.Errorf("unexpected publication request: %s %s", r.Method, r.URL.Path)
						w.WriteHeader(http.StatusForbidden)

						return true
					}

					if r.URL.Path != tc.path {
						return false
					}

					metadata := monitorRunMetadata(42, 2)
					if value == nil {
						delete(metadata, tc.field)
					} else {
						metadata[tc.field] = value
					}

					writeFakeJSON(w, metadata)

					return true
				})

				_, err := publisher.PublishResult(t.Context(), databranch.ResultHandoff{
					OperationID: "op-scan-42", Phase: databranch.PhaseScan, RunID: 42, RunAttempt: 2,
					ArtifactID: 7, PayloadDigest: operation.PayloadDigest([]byte("unused")),
				})
				if !errors.Is(err, ErrArtifactBinding) {
					t.Fatalf("producer coordinate error = %v, want ErrArtifactBinding", err)
				}
			})
		}
	}
}

func directTestPublisher(t *testing.T, fake *fakeGit, override func(http.ResponseWriter, *http.Request) bool) Publisher {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if override != nil && override(w, r) {
			return
		}

		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"+directRepo+"/actions/runs/"):
			var (
				runID   int64
				attempt int
			)

			_, _ = fmt.Sscanf(r.URL.Path, "/repos/"+directRepo+"/actions/runs/%d/attempts/%d", &runID, &attempt)
			writeFakeJSON(w, monitorRunMetadata(runID, attempt))
		case strings.HasPrefix(r.URL.Path, "/repos/"+directRepo+"/compare/main..."):
			writeFakeJSON(w, map[string]string{"status": "identical"})
		case r.URL.Path == "/repos/"+directRepo+"/commits":
			fake.directTestRecordCommit(w, r)
		default:
			fake.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)

	api, err := NewGitAPI(GitAPIOptions{Repository: directRepo, Token: "fixture-token", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}

	publisher := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond, VerifyHead: func(context.Context, string) error { return nil }}
	if _, err := publisher.Bootstrap(t.Context()); err != nil {
		t.Fatal(err)
	}

	return publisher
}

func (f *fakeGit) directTestRecordCommit(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	path := r.URL.Query().Get("path")

	commit := f.commits[r.URL.Query().Get("sha")]
	for len(commit.parents) > 0 {
		parent := f.commits[commit.parents[0]]
		if f.trees[parent.tree][path] == "" {
			writeFakeJSON(w, []map[string]string{{"sha": commit.sha}})

			return
		}

		commit = parent
	}

	writeFakeJSON(w, []string{})
}

func TestDirectDecisionRejectsAProducerAttemptFromAnotherActor(t *testing.T) {
	t.Parallel()

	authorized := false
	fake := newFakeGit()
	publisher := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/repos/"+directRepo+"/actions/runs/42/attempts/1" {
			return false
		}

		bot := map[string]any{"login": operation.OperatorBot, "id": 363122711}

		trigger := map[string]any{"login": "untrusted-user", "id": 3}
		if authorized {
			trigger = bot
		}

		writeFakeJSON(w, map[string]any{
			"id": 42, "run_attempt": 1, "path": ".github/workflows/decision.yml", "event": "workflow_dispatch",
			"head_branch": "main", "head_sha": strings.Repeat("a", 40), "head_repository": map[string]string{"full_name": directRepo},
			"actor": bot, "triggering_actor": trigger,
		})

		return true
	})

	handoff := databranch.ResultHandoff{RunID: 42, RunAttempt: 1, Phase: databranch.PhaseDecision}
	if _, err := publisher.API.verifyDirectRun(t.Context(), handoff); !errors.Is(err, ErrArtifactBinding) {
		t.Fatalf("untrusted triggering actor error = %v", err)
	}

	authorized = true

	if _, err := publisher.API.verifyDirectRun(t.Context(), handoff); err != nil {
		t.Fatalf("original operator App actor error = %v", err)
	}
}

func TestDirectOperatorEffectKeepsHumanAttribution(t *testing.T) {
	t.Parallel()

	_, _, effect := operatorEffectFixture()
	effect.Run.Workflow = "decision.yml"
	run := ActionsRun{CreatedAt: testPublishTime, Repository: effect.Run.Repository, ID: effect.Run.ID, Attempt: effect.Run.Attempt, Workflow: effect.Run.Workflow}
	handoff := databranch.ResultHandoff{Phase: databranch.PhaseEffect, OperationID: effect.OperationID}

	bound, err := bindDirectEnvelope(effect, handoff, run)
	if err != nil || bound.Actor != operation.OperatorActor {
		t.Fatalf("operator effect actor = %q, error = %v", bound.Actor, err)
	}
}

func TestOperatorScanKeepsRequestOnMaintainerRerun(t *testing.T) {
	t.Parallel()

	event, _ := directScanFixture(t, 42, 2, "snapcrafters/example", testPublishTime)
	event.RequestID = "req-scan"
	run := ActionsRun{
		Repository: event.Run.Repository, Workflow: event.Run.Workflow, ID: 42, Attempt: 2,
		Event: "workflow_dispatch", Actor: operation.OperatorBot, ActorID: 363122711, TriggeringActor: "maintainer",
	}
	handoff := databranch.ResultHandoff{Phase: databranch.PhaseScan, OperationID: event.OperationID}

	result, err := bindDirectEnvelope(event, handoff, run)
	if err != nil || result.Actor != operation.OperatorActor || result.RequestID != event.RequestID {
		t.Fatalf("operator scan rerun = %+v, %v", result, err)
	}

	run.ActorID++
	if _, err := bindDirectEnvelope(event, handoff, run); !errors.Is(err, ErrArtifactBinding) {
		t.Fatalf("lookalike operator scan origin = %v", err)
	}
}
