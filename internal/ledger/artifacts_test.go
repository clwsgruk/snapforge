package ledger

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

type fakeActions struct {
	artifacts     []actionsArtifact
	runs          map[int64]map[int]ActionsRun
	downloads     map[int64][]byte
	downloadCalls map[int64]int
	attemptCalls  map[int64]int
	compareStatus string
}

func newFakeActions() *fakeActions {
	return &fakeActions{
		runs: make(map[int64]map[int]ActionsRun), downloads: make(map[int64][]byte),
		downloadCalls: make(map[int64]int), attemptCalls: make(map[int64]int), compareStatus: "behind",
	}
}

func (f *fakeActions) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page == 0 {
		page = 1
	}

	switch {
	case r.URL.Path == "/repos/clwsgruk/snapforge/actions/artifacts":
		start := min((page-1)*100, len(f.artifacts))
		end := min(start+100, len(f.artifacts))
		writeFakeJSON(w, map[string]any{"artifacts": f.artifacts[start:end]})
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/actions/artifacts/") && strings.HasSuffix(r.URL.Path, "/zip"):
		id, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/actions/artifacts/"), "/zip"), 10, 64)

		data, ok := f.downloads[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		f.downloadCalls[id]++

		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(data)
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/actions/runs/"):
		f.serveRun(w, r)
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/compare/gha..."):
		writeFakeJSON(w, map[string]any{"status": f.compareStatus})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeActions) serveRun(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/actions/runs/")
	parts := strings.Split(path, "/")
	id, _ := strconv.ParseInt(parts[0], 10, 64)

	attempt := 0
	if len(parts) == 3 && parts[1] == "attempts" {
		attempt, _ = strconv.Atoi(parts[2])
		f.attemptCalls[id]++
	}

	candidates := f.runs[id]
	if len(candidates) == 0 {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	if attempt == 0 {
		for candidate := range candidates {
			if candidate > attempt {
				attempt = candidate
			}
		}
	}

	run, ok := candidates[attempt]
	if !ok {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	run.LatestAttempt = len(candidates)
	for candidate := range candidates {
		run.LatestAttempt = max(run.LatestAttempt, candidate)
	}

	run.ID = id
	writeFakeJSON(w, map[string]any{
		"id": run.ID, "run_attempt": run.Attempt, "path": ".github/workflows/" + run.Workflow,
		"event": run.Event, "head_branch": run.HeadBranch, "head_sha": run.HeadSHA,
		"display_title": run.DisplayTitle, "status": run.Status, "conclusion": run.Conclusion,
		"actor":            map[string]any{"login": run.Actor, "id": run.ActorID},
		"triggering_actor": map[string]any{"login": run.TriggeringActor, "id": run.TriggeringActorID},
		"updated_at":       run.UpdatedAt, "head_repository": map[string]any{"full_name": run.HeadRepository},
	})
}

func validRun(id int64, attempt int) ActionsRun {
	return ActionsRun{
		Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: id, Attempt: attempt, LatestAttempt: attempt,
		Event: "workflow_dispatch", HeadRepository: "clwsgruk/snapforge", HeadBranch: "gha",
		HeadSHA: fmt.Sprintf("%040d", id), TriggeringActor: "github-actions[bot]", TriggeringActorID: 41898282,
		UpdatedAt: time.Unix(1_700_000_100, 0).UTC(),
	}
}

func artifactZIP(envelope []byte) []byte {
	var buffer bytes.Buffer

	writer := zip.NewWriter(&buffer)

	member, err := writer.Create("envelope.json")
	if err != nil {
		panic(err)
	}

	if _, err := member.Write(envelope); err != nil {
		panic(err)
	}

	if err := writer.Close(); err != nil {
		panic(err)
	}

	return buffer.Bytes()
}

func newActionsAPI(t *testing.T, fake *fakeActions) *GitAPI {
	t.Helper()

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	api, err := NewGitAPI(GitAPIOptions{Repository: "clwsgruk/snapforge", Token: "app-token", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("NewGitAPI(): %v", err)
	}

	return api
}

func addEventArtifact(fake *fakeActions, id int64, createdAt time.Time, event operation.Envelope) {
	encoded, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}

	fake.artifacts = append(fake.artifacts, actionsArtifact{
		ID: id, Name: EnvelopeArtifactPrefix + event.EventID, CreatedAt: createdAt,
		WorkflowRun: struct {
			ID int64 `json:"id"`
		}{ID: event.Run.ID},
	})
	fake.downloads[id] = artifactZIP(encoded)
}

func TestCollectorPaginationCancellationAndLateArtifact(t *testing.T) {
	batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
	fake := newFakeActions()
	fake.runs[42] = map[int]ActionsRun{1: validRun(42, 1)}

	createdAt := time.Unix(1_700_100_000, 0).UTC()
	for id := int64(1); id <= 100; id++ {
		fake.artifacts = append(fake.artifacts, actionsArtifact{ID: id, Name: "unrelated", CreatedAt: createdAt.Add(-time.Duration(id) * time.Hour)})
	}

	addEventArtifact(fake, 101, createdAt, batch)
	slices.SortFunc(fake.artifacts, func(left, right actionsArtifact) int { return right.CreatedAt.Compare(left.CreatedAt) })

	collector := Collector{API: newActionsAPI(t, fake), Now: func() time.Time { return createdAt }}

	first, err := collector.Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(first.Events) != 1 || len(first.Cursor.AcknowledgedArtifacts) != 1 {
		t.Fatalf("first drain = %+v", first)
	}

	if _, err := collector.Collect(t.Context(), nil); err != nil {
		t.Fatalf("cancelled redrain: %v", err)
	}

	second, err := collector.Collect(t.Context(), first.Cursor)
	if err != nil {
		t.Fatalf("acknowledged redrain: %v", err)
	}

	if len(second.Events) != 0 || fake.downloadCalls[101] != 2 {
		t.Fatalf("acknowledged artifact was downloaded again: events=%d downloads=%d", len(second.Events), fake.downloadCalls[101])
	}

	// A late upload from an older run is found by artifact creation time, not
	// global run ID order, and is independently attempt-verified.
	older, _ := testScanEvents(41, "snapcrafters/older", time.Unix(1_699_000_000, 0).UTC(), nil)
	fake.runs[41] = map[int]ActionsRun{1: validRun(41, 1)}
	addEventArtifact(fake, 202, createdAt.Add(-24*time.Hour), older)
	slices.SortFunc(fake.artifacts, func(left, right actionsArtifact) int { return right.CreatedAt.Compare(left.CreatedAt) })

	third, err := collector.Collect(t.Context(), second.Cursor)
	if err != nil {
		t.Fatalf("late artifact drain: %v", err)
	}

	if len(third.Events) != 1 || third.Events[0].EventID != older.EventID {
		t.Fatalf("older run's late artifact was lost: %+v", third.Events)
	}
}

func TestCollectorForkQuarantineAndOtherArtifactProceeds(t *testing.T) {
	fork, _ := testScanEvents(41, "snapcrafters/fork", time.Unix(1_700_000_000, 0).UTC(), nil)
	valid, _ := testScanEvents(42, "snapcrafters/valid", time.Unix(1_700_000_100, 0).UTC(), nil)
	fake := newFakeActions()
	forkRun := validRun(41, 1)
	forkRun.HeadRepository = "fork/snapforge"
	fake.runs[41] = map[int]ActionsRun{1: forkRun}
	fake.runs[42] = map[int]ActionsRun{1: validRun(42, 1)}
	addEventArtifact(fake, 1, time.Unix(1_700_100_000, 0).UTC(), fork)
	addEventArtifact(fake, 2, time.Unix(1_700_100_100, 0).UTC(), valid)
	slices.SortFunc(fake.artifacts, func(left, right actionsArtifact) int { return right.CreatedAt.Compare(left.CreatedAt) })

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 1 || collected.Events[0].EventID != valid.EventID || len(collected.Quarantined) != 1 {
		t.Fatalf("fork was not quarantined while valid artifact proceeded: %+v", collected)
	}

	if !strings.Contains(collected.Quarantined[0].Reason, "head must be") {
		t.Fatalf("fork quarantine reason = %q", collected.Quarantined[0].Reason)
	}

	again, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), collected.Cursor)
	if err != nil {
		t.Fatalf("quarantined redrain: %v", err)
	}

	if len(again.Events) != 0 || len(again.Quarantined) != 0 || fake.downloadCalls[2] != 1 {
		t.Fatalf("handled artifacts were not skipped: %+v", again)
	}
}

func TestCollectorDecisionActorBinding(t *testing.T) {
	intent := operation.NewIntent(operation.ActionRerun, "action-one", "binding-one", "")
	decisionEvent := func(run ActionsRun) operation.Envelope {
		producer := operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}

		return operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-decision-42", OperationID: "op-decision-request-1",
			Kind: operation.KindDecision, Run: &producer, Status: operation.StatusSucceeded, Outcome: operation.OutcomeApproved,
			RequestID: "request-1", Intent: &intent, Subject: operation.Subject{Repository: "snapcrafters/example"}, OccurredAt: time.Unix(1_700_000_000, 0).UTC(),
		}
	}
	wrongRun := validRun(42, 1)
	wrongRun.Workflow = "decision.yml"
	wrongRun.DisplayTitle = "snapforge:decision:op=op-decision-request-1;repo=snapcrafters/example;finding=-;proposal=-;action=-;request=request-1;parent=-;retry=-;actor=jnsgruk;intent=" + intent.Digest()
	valid := validRun(43, 1)
	valid.Workflow = "decision.yml"
	valid.TriggeringActor = "snapforge-operator[bot]"
	valid.TriggeringActorID = 363122711
	valid.DisplayTitle = "snapforge:decision:op=op-decision-request-1;repo=snapcrafters/example;finding=-;proposal=-;action=-;request=request-1;parent=-;retry=-;actor=jnsgruk;intent=" + intent.Digest()
	validEvent := decisionEvent(valid)
	validEvent.EventID = "evt-decision-43"
	validEvent.OperationID = "op-decision-request-1"
	validEvent.Run.ID = 43

	fake := newFakeActions()
	fake.runs[42] = map[int]ActionsRun{1: wrongRun}
	fake.runs[43] = map[int]ActionsRun{1: valid}
	addEventArtifact(fake, 1, time.Unix(1_700_100_000, 0).UTC(), decisionEvent(wrongRun))
	addEventArtifact(fake, 2, time.Unix(1_700_100_100, 0).UTC(), validEvent)

	apply := validEvent
	apply.Kind, apply.OperationID, apply.EventID = operation.KindApply, "op-apply-request-1", "evt-apply-43"
	apply.Outcome, apply.Status = operation.OutcomeSkippedNoWriteCredential, operation.StatusSkipped
	addEventArtifact(fake, 3, time.Unix(1_700_100_200, 0).UTC(), apply)
	slices.SortFunc(fake.artifacts, func(left, right actionsArtifact) int { return right.CreatedAt.Compare(left.CreatedAt) })

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Quarantined) != 1 || len(collected.Events) != 2 ||
		collected.Events[0].Kind != operation.KindApply || collected.Events[0].Actor != "jnsgruk" ||
		collected.Events[1].Kind != operation.KindDecision || collected.Events[1].Actor != "jnsgruk" {
		t.Fatalf("decision and reusable apply were not independently bound: %+v", collected)
	}
}

func TestCollectorRejectsUnreachableHead(t *testing.T) {
	batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
	fake := newFakeActions()
	fake.runs[42] = map[int]ActionsRun{1: validRun(42, 1)}
	fake.compareStatus = "diverged"
	addEventArtifact(fake, 1, time.Unix(1_700_100_000, 0).UTC(), batch)

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 0 || len(collected.Quarantined) != 1 || !strings.Contains(collected.Quarantined[0].Reason, "not reachable") {
		t.Fatalf("unreachable head was not quarantined: %+v", collected)
	}
}

func TestCollectorVerifiesOlderRerunAttempt(t *testing.T) {
	batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
	fake := newFakeActions()
	fake.runs[42] = map[int]ActionsRun{1: validRun(42, 1), 2: validRun(42, 2)}
	addEventArtifact(fake, 1, time.Unix(1_700_100_000, 0).UTC(), batch)

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect() rerun: %v", err)
	}

	if len(collected.Events) != 1 || collected.Events[0].Run.Attempt != 1 || fake.attemptCalls[42] != 1 {
		t.Fatalf("older attempt was not fetched and accepted: %+v calls=%d", collected.Events, fake.attemptCalls[42])
	}
}

func TestMalformedEnvelopeBecomesWorkerError(t *testing.T) {
	batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
	fake := newFakeActions()
	fake.runs[42] = map[int]ActionsRun{1: validRun(42, 1)}
	fake.artifacts = append(fake.artifacts, actionsArtifact{ID: 1, Name: EnvelopeArtifactPrefix + batch.EventID, CreatedAt: time.Unix(1_700_100_000, 0).UTC(), WorkflowRun: struct {
		ID int64 `json:"id"`
	}{ID: 42}})
	fake.downloads[1] = artifactZIP([]byte("not JSON"))

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 0 || len(collected.Quarantined) != 1 || collected.Quarantined[0].OperationID != "op-scan-42" {
		t.Fatalf("malformed envelope was not quarantined with API bindings: %+v", collected)
	}
}

func TestCollectorMarksRetentionGap(t *testing.T) {
	fake := newFakeActions()
	createdAt := time.Unix(1_700_000_000, 0).UTC()
	fake.artifacts = append(fake.artifacts, actionsArtifact{
		ID: 1, Name: EnvelopeArtifactPrefix + "evt-expired", Expired: true, CreatedAt: createdAt,
	})
	now := createdAt.Add(61 * 24 * time.Hour)

	collected, err := (Collector{API: newActionsAPI(t, fake), Now: func() time.Time { return now }}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if collected.Backlog == nil || !collected.Backlog.RetentionGap || collected.Backlog.LagSeconds < int64(60*24*time.Hour/time.Second) {
		t.Fatalf("expired artifact has no retention-gap marker: %+v", collected.Backlog)
	}

	if fake.downloadCalls[1] != 0 {
		t.Fatal("expired artifact was downloaded")
	}
}

func TestArtifactQuarantineIsRedactedAndAudited(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		change := Change{Dashboard: EmptyDashboard("test", time.Unix(1_700_000_000, 0).UTC())}
		secret := "ghp_" + strings.Repeat("a", 36)
		input := QuarantineInput{
			ArtifactID: 1, EventID: "artifact-1", OperationID: "op-scan-42", Kind: operation.KindScan,
			Actor: "github-actions[bot]", Reason: hegel.Draw(ht, hegel.Text().MaxSize(40)) + " Authorization: token " + secret,
		}

		change, err := ApplyQuarantine(change, []QuarantineInput{input}, testOptions())
		if err != nil {
			ht.Fatalf("ApplyQuarantine(): %v", err)
		}

		if len(change.Dashboard.Quarantined) != 1 || strings.Contains(change.Dashboard.Quarantined[0].Reason, secret) {
			ht.Fatalf("quarantine reason was not redacted: %+v", change.Dashboard.Quarantined)
		}

		for _, record := range change.Records {
			if strings.HasPrefix(record.Path, "audit/") {
				receipt, err := DecodeAuditRecord(record.Content)
				if err != nil {
					ht.Fatalf("DecodeAuditRecord(): %v", err)
				}

				if receipt.Accepted {
					ht.Fatal("quarantined artifact was marked accepted")
				}
			}
		}
	})
}

func TestRunNameBindingProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,24}`, true))
		title := "snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=2"

		binding, err := parseRunName(title, operation.KindRepair)
		if err != nil {
			ht.Fatalf("parseRunName(): %v", err)
		}

		if binding.OperationID != id || binding.Subject.Repository != "snapcrafters/example" || binding.Subject.FindingID != "finding-1" || binding.RepairIteration != 2 {
			ht.Fatalf("binding = %+v", binding)
		}

		mutation := hegel.Draw(ht, hegel.SampledFrom([]string{
			title + ";parent=op-evil",
			title + ";finding=finding-2",
			"snapforge:repair:op=" + id + ";finding=finding-1;repo=snapcrafters/example;parent=-;retry=-;iteration=2",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=99",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=01",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=+1",
		}))
		if _, err := parseRunName(mutation, operation.KindRepair); err == nil {
			ht.Fatalf("reordered or injected run-name %q was accepted", mutation)
		}
	})
}

func TestZIPInputHandling(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		data := hegel.Draw(ht, hegel.Binary(0, 512))
		if _, err := readArtifactZIP(data); err == nil {
			ht.Fatalf("readArtifactZIP(%q) unexpectedly succeeded", data)
		}
	})
}

func TestCursorOnlyPublicationIsDurable(t *testing.T) {
	api, _, _ := newFakeAPI(t)

	publisher := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond}
	if _, err := publisher.Bootstrap(t.Context()); err != nil {
		t.Fatalf("Bootstrap(): %v", err)
	}

	cursor := &PublicationCursor{
		SchemaVersion: RecordSchemaVersion, ArtifactCreatedAt: time.Unix(1_700_100_000, 0).UTC(), CollectedAt: time.Unix(1_700_100_100, 0).UTC(),
		AcknowledgedArtifacts: []ArtifactCursorEntry{{ID: 101, CreatedAt: time.Unix(1_700_100_000, 0).UTC()}},
	}
	if _, err := publisher.PublishWithCursor(t.Context(), nil, cursor); err != nil {
		t.Fatalf("PublishWithCursor(): %v", err)
	}

	head, err := api.currentHead(t.Context())
	if err != nil {
		t.Fatalf("currentHead(): %v", err)
	}

	state, err := api.Load(t.Context(), head, nil)
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}

	if !state.Cursor.Equal(cursor) {
		t.Fatalf("durable cursor = %+v, want %+v", state.Cursor, cursor)
	}

	replay, err := publisher.PublishWithCursor(t.Context(), nil, cursor)
	if err != nil {
		t.Fatalf("cursor replay: %v", err)
	}

	if replay.CommitSHA != "" {
		t.Fatalf("unchanged cursor created commit %s", replay.CommitSHA)
	}
}

func TestWorkflowBase(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		input := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9_./-]{0,80}`, true))
		trimmed := strings.TrimRight(input, "/")

		want := ""
		if trimmed != "" {
			want = path.Base(trimmed)
		}

		if got := workflowBase(input); got != want {
			ht.Fatalf("workflowBase(%q) = %q, want %q", input, got, want)
		}
	})
}

func TestScanRequestIsBoundToOperatorApp(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		request := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,24}`, true))
		run := ActionsRun{
			Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", Event: "workflow_dispatch", ID: 113, Attempt: 1,
			DisplayTitle: "snapforge:scan:request=" + request + ";actor=" + operation.OperatorActor,
			Actor:        operation.OperatorBot, ActorID: 363122711, TriggeringActor: "maintainer", TriggeringActorID: 100,
		}

		binding, err := expectedForRun(run)
		if err != nil || binding.RequestID != request || binding.OperationID != "op-scan-113" || auditActorForRun(run) != operation.OperatorActor {
			ht.Fatalf("operator binding = %+v, audit actor = %q, err = %v", binding, auditActorForRun(run), err)
		}

		switch hegel.Draw(ht, hegel.Integers[int](0, 2)) {
		case 0:
			run.Event = "schedule"
		case 1:
			run.Actor = "clwsgruk"
		case 2:
			run.ActorID++
		}

		binding, err = expectedForRun(run)
		if err != nil || binding.RequestID != "" || auditActorForRun(run) == operation.OperatorActor {
			ht.Fatalf("non-operator binding = %+v, audit actor = %q, err = %v", binding, auditActorForRun(run), err)
		}
	})
}
