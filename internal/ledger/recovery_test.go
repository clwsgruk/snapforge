package ledger

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func recoveredRepairEvent() operation.Envelope {
	original := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1}
	recorder := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "sweep.yml", ID: 99, Attempt: 1}

	event, err := operation.RecoveredRecord(operation.Expected{
		OperationID: "op-repair-42", Kind: operation.KindRepair, Run: original, RecordedBy: &recorder,
		RepairIteration: 1, Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-1"},
		OccurredAt: time.Unix(1_700_000_100, 0).UTC(),
	}, operation.OutcomeCancelled, "")
	if err != nil {
		panic(err)
	}

	return event
}

func recoveredRepairRuns() map[int64]map[int]ActionsRun {
	original := validRun(42, 1)
	original.Workflow = "repair.yml"
	original.Status, original.Conclusion = "completed", "cancelled"
	original.DisplayTitle = "snapforge:repair:op=op-repair-42;repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=1;request=-"

	recorder := validRun(99, 1)
	recorder.Workflow = "sweep.yml"
	recorder.Event = "schedule"
	recorder.DisplayTitle = "snapforge:sweep:op=op-sweep-99;repo=-;finding=-;proposal=-;action=-;request=-;parent=-;retry=-"

	return map[int64]map[int]ActionsRun{42: {1: original}, 99: {1: recorder}}
}

func addSweepArtifact(fake *fakeActions, artifactID int64, event operation.Envelope) {
	encoded, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}

	fake.artifacts = append(fake.artifacts, actionsArtifact{
		ID: artifactID, Name: EnvelopeArtifactPrefix + event.EventID, CreatedAt: time.Unix(1_700_100_000, 0).UTC(),
		WorkflowRun: struct {
			ID int64 `json:"id"`
		}{ID: event.RecordedBy.ID},
	})
	fake.downloads[artifactID] = artifactZIP(encoded)
}

func TestCollectorVerifiesRecoveredOutcomeAgainstBothRuns(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()
	addSweepArtifact(fake, 1, recoveredRepairEvent())

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 1 || len(collected.Quarantined) != 0 {
		t.Fatalf("recovered collection = %+v", collected)
	}

	event := collected.Events[0]
	if event.OperationID != "op-repair-42" || event.Kind != operation.KindRepair || event.Outcome != operation.OutcomeCancelled ||
		event.Run.ID != 42 || event.RecordedBy.ID != 99 || event.Actor != "github-actions[bot]" {
		t.Fatalf("recovered event = %+v", event)
	}
}

func TestCollectorRejectsRecoveredBindingMutations(t *testing.T) {
	t.Parallel()

	mutations := []struct {
		name   string
		mutate func(*operation.Envelope)
	}{
		{name: "operation", mutate: func(event *operation.Envelope) { event.OperationID = "op-repair-other" }},
		{name: "subject", mutate: func(event *operation.Envelope) { event.Subject.FindingID = "finding-other" }},
		{name: "original run", mutate: func(event *operation.Envelope) { event.Run.ID = 43 }},
		{name: "recorder", mutate: func(event *operation.Envelope) { event.RecordedBy.ID = 42 }},
		{name: "kind", mutate: func(event *operation.Envelope) { event.Kind = operation.KindApply }},
		{name: "event ID", mutate: func(event *operation.Envelope) { event.EventID = "evt-wrong" }},
		{name: "opposite conclusion", mutate: func(event *operation.Envelope) {
			event.Status = operation.StatusFailed
			event.Outcome = operation.OutcomeInterrupted
		}},
		{name: "iteration", mutate: func(event *operation.Envelope) { event.RepairIteration = 0 }},
		{name: "actor", mutate: func(event *operation.Envelope) { event.Actor = "jnsgruk" }},
		{name: "non-terminal", mutate: func(event *operation.Envelope) {
			event.Status = operation.StatusRunning
			event.Outcome = ""
			event.OperatorRetryAllowed = false
		}},
	}

	hegel.Test(t, func(ht *hegel.T) {
		mutation := hegel.Draw(ht, hegel.SampledFrom(mutations))
		ht.Note("mutation: " + mutation.name)

		event := recoveredRepairEvent()
		mutation.mutate(&event)

		fake := newFakeActions()
		fake.runs = recoveredRepairRuns()
		addSweepArtifact(fake, 1, event)

		collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
		if err != nil {
			ht.Fatalf("Collect(): %v", err)
		}

		if len(collected.Events) != 0 || len(collected.Quarantined) != 1 {
			ht.Fatalf("mutated recovery was not quarantined: %+v", collected)
		}
	})
}

func TestRecoveredFallbackCannotOverwriteRetainedTerminalEvent(t *testing.T) {
	t.Parallel()

	actual := recoveredRepairEvent()
	actual.EventID = "evt-real-terminal"
	actual.RecordedBy = nil
	actual.Status = operation.StatusSucceeded
	actual.Outcome = operation.OutcomeValidated
	actual.OperatorRetryAllowed = false
	actual.RepairIteration = 2
	actual.Reason = "validated candidate"
	actual.OccurredAt = time.Unix(1_700_000_100, 0).UTC()

	fallback := recoveredRepairEvent()
	fallback.EventID = "evt-generic-unknown"
	fallback.Status = operation.StatusUnknown
	fallback.Outcome = operation.OutcomeUnknown
	fallback.OccurredAt = time.Unix(1_700_000_300, 0).UTC()

	// Submit the later fallback first: Apply must order by occurrence and then
	// protect the committed real terminal event from every generic recovery.
	change, err := Apply(testBase(), []operation.Envelope{fallback, actual}, testOptions())
	if err != nil {
		t.Fatalf("Apply(): %v", err)
	}

	if len(change.Dashboard.Operations) != 1 {
		t.Fatalf("operations = %+v", change.Dashboard.Operations)
	}

	projected := change.Dashboard.Operations[0]
	if projected.Outcome != operation.OutcomeValidated || projected.Status != operation.StatusSucceeded || projected.Reason != "validated candidate" {
		t.Fatalf("generic fallback replaced the real outcome: %+v", projected)
	}
}

func TestCollectorVerifiesOlderSweepAttempt(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()
	second := validRun(99, 2)
	second.Workflow = "sweep.yml"
	second.Event = "workflow_dispatch"
	second.DisplayTitle = fake.runs[99][1].DisplayTitle
	fake.runs[99][2] = second
	addSweepArtifact(fake, 1, recoveredRepairEvent())

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 1 || fake.attemptCalls[99] != 1 {
		t.Fatalf("older recording attempt was not verified: events=%+v calls=%d", collected.Events, fake.attemptCalls[99])
	}
}

func TestCollectorRejectsRecoveryForActiveOriginalAttempt(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()
	original := fake.runs[42][1]
	original.Status, original.Conclusion = "in_progress", ""
	fake.runs[42][1] = original
	addSweepArtifact(fake, 1, recoveredRepairEvent())

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 0 || len(collected.Quarantined) != 1 {
		t.Fatalf("active attempt recovery was not quarantined: %+v", collected)
	}
}

func TestCollectorRejectsSupersededOriginalAttempt(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()
	newer := fake.runs[42][1]
	newer.Attempt, newer.Status, newer.Conclusion = 2, "in_progress", ""
	fake.runs[42][2] = newer
	addSweepArtifact(fake, 1, recoveredRepairEvent())

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 0 || len(collected.Quarantined) != 1 ||
		!strings.Contains(collected.Quarantined[0].Reason, "superseded by attempt 2") {
		t.Fatalf("superseded recovery was not quarantined: %+v", collected)
	}
}

func TestRecoveringTheSameAttemptTwiceHasOneReceipt(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()
	first := recoveredRepairEvent()
	addSweepArtifact(fake, 1, first)

	secondRun := fake.runs[99][1]
	secondRun.ID, secondRun.DisplayTitle = 100, "snapforge:sweep:op=op-sweep-100;repo=-;finding=-;proposal=-;action=-;request=-;parent=-;retry=-"
	secondRun.TriggeringActor, secondRun.TriggeringActorID, secondRun.Event = "jnsgruk", 12, "workflow_dispatch"
	fake.runs[100] = map[int]ActionsRun{1: secondRun}
	second := first
	recorder := *second.RecordedBy
	recorder.ID = 100
	second.RecordedBy = &recorder
	second.Reason, second.OccurredAt = "the second sweep's observation", first.OccurredAt.Add(time.Hour)
	addSweepArtifact(fake, 2, second)

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("Collect(): %v", err)
	}

	if len(collected.Events) != 2 || len(collected.Quarantined) != 0 {
		t.Fatalf("collection = %+v", collected)
	}

	change, err := Apply(testBase(), collected.Events, testOptions())
	if err != nil {
		t.Fatalf("Apply(): %v", err)
	}

	if len(change.Dashboard.Audit) != 1 || len(change.Dashboard.Quarantined) != 0 {
		t.Fatalf("recovery replay produced duplicate state or quarantine: %+v", change.Dashboard)
	}
}

func TestRetainedTerminalEventSupersedesACommittedRecovery(t *testing.T) {
	t.Parallel()

	for _, runAttempt := range []int{1, 2} {
		t.Run(fmt.Sprintf("worker attempt %d", runAttempt), func(t *testing.T) {
			assertRetainedTerminalSupersedesRecovery(t, runAttempt)
		})
	}
}

func assertRetainedTerminalSupersedesRecovery(t *testing.T, runAttempt int) {
	t.Helper()

	fallback := recoveredRepairEvent()

	first, err := Apply(testBase(), []operation.Envelope{fallback}, testOptions())
	if err != nil {
		t.Fatalf("commit fallback: %v", err)
	}

	actual := fallback
	actualRun := *fallback.Run
	actualRun.Attempt = runAttempt
	actual.Run = &actualRun
	actual.EventID, actual.RecordedBy = "evt-late-terminal", nil
	actual.Status, actual.Outcome = operation.StatusSucceeded, operation.OutcomeValidated
	actual.OperatorRetryAllowed, actual.RepairIteration = false, 2
	actual.Reason, actual.OccurredAt = "validated candidate", fallback.OccurredAt.Add(-time.Minute)

	base := NewState(testBase().Head, first.Dashboard)
	for _, record := range first.Records {
		if record.Path == databranch.OperationPath(fallback.OperationID) {
			decoded, err := databranch.DecodeOperationRecord(record.Content)
			if err != nil {
				t.Fatalf("decode fallback operation: %v", err)
			}

			base.Operations[decoded.Operation.ID] = decoded
		}
	}

	change, err := Apply(base, []operation.Envelope{actual}, testOptions())
	if err != nil {
		t.Fatalf("apply retained terminal: %v", err)
	}

	projected := change.Dashboard.Operations[0]
	if projected.Outcome != operation.OutcomeValidated || projected.Status != operation.StatusSucceeded ||
		projected.Reason != actual.Reason || !projected.CompletedAt.Equal(actual.OccurredAt) {
		t.Fatalf("actual terminal event did not replace recovery: %+v", projected)
	}
}

func TestCollectorAuthenticatesRetainedAutomaticAttemptAfterUnauthorizedRerun(t *testing.T) {
	t.Parallel()

	fake := newFakeActions()
	fake.runs = recoveredRepairRuns()

	subject := operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-1", ActionID: "action-1"}
	operationID, requestID := operation.AutomaticEffectIDs(subject.Repository, subject.FindingID)
	lineage := operation.Lineage{ParentOperationID: "op-scan-1"}
	intent := operation.NewIntent(operation.ActionRerun, subject.ActionID, "binding-one", "")
	binding := operation.AutomaticEffectBinding{
		OperationID: operationID, RequestID: requestID, Subject: subject, Lineage: lineage, IntentDigest: intent.Digest(),
	}

	title, err := binding.RunName()
	if err != nil {
		t.Fatalf("automatic title: %v", err)
	}

	original := fake.runs[42][1]
	original.Workflow, original.DisplayTitle = operation.AutomaticEffectWorkflow, title
	original.Actor, original.ActorID = operation.AutomaticRepairActor, operation.AutomaticRepairActorID
	fake.runs[42][1] = original
	rerun := original
	rerun.Attempt, rerun.TriggeringActor, rerun.TriggeringActorID = 2, "maintainer", 12345
	fake.runs[42][2] = rerun

	run := operation.Run{Repository: original.Repository, Workflow: original.Workflow, ID: original.ID, Attempt: original.Attempt}
	recorder := *recoveredRepairEvent().RecordedBy

	recovered, err := operation.RecoveredRecord(operation.Expected{
		OperationID: operationID, Kind: operation.KindApply, Run: run, RecordedBy: &recorder,
		Subject: subject, Lineage: lineage, RequestID: requestID, OccurredAt: original.UpdatedAt,
	}, operation.OutcomeCancelled, "")
	if err != nil {
		t.Fatalf("automatic recovery envelope: %v", err)
	}

	addSweepArtifact(fake, 1, recovered)

	admission := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-auto-original-admission", OperationID: operationID,
		Kind: operation.KindApply, Status: operation.StatusRunning, Subject: subject, Lineage: lineage, RequestID: requestID,
		Actor: operation.AutomaticRepairActor, Intent: &intent, Run: &run, OccurredAt: original.UpdatedAt.Add(-time.Minute),
	}
	addEventArtifact(fake, 2, admission.OccurredAt, admission)

	unauthorized := admission
	unauthorized.EventID = "evt-auto-maintainer-admission"
	unauthorizedRun := run
	unauthorizedRun.Attempt = 2
	unauthorized.Run = &unauthorizedRun
	addEventArtifact(fake, 3, original.UpdatedAt, unauthorized)

	untrusted := original
	untrusted.ID, untrusted.HeadBranch = 44, "untrusted"
	fake.runs[44] = map[int]ActionsRun{1: untrusted}
	spoofedArtifact := admission
	spoofedArtifact.EventID = "evt-auto-untrusted-admission"
	spoofedRun := run
	spoofedRun.ID = 44
	spoofedArtifact.Run = &spoofedRun
	addEventArtifact(fake, 4, original.UpdatedAt, spoofedArtifact)

	collected, err := (Collector{API: newActionsAPI(t, fake)}).Collect(t.Context(), nil)
	if err != nil {
		t.Fatalf("collect retained automatic attempts: %v", err)
	}

	if len(collected.Events) != 2 || len(collected.Quarantined) != 2 ||
		fake.attemptCalls[42] != 3 || fake.downloadCalls[4] != 0 {
		t.Fatalf("automatic collection = %+v, attempt calls = %d, untrusted downloads = %d", collected, fake.attemptCalls[42], fake.downloadCalls[4])
	}

	for _, quarantine := range collected.Quarantined {
		if quarantine.EventID != unauthorized.EventID && quarantine.EventID != spoofedArtifact.EventID {
			t.Fatalf("quarantined wrong automatic attempt: %+v", quarantine)
		}
	}

	for _, event := range collected.Events {
		if event.Run == nil || *event.Run != run || event.OperationID != operationID {
			t.Fatalf("accepted wrong automatic attempt: %+v", event)
		}
	}
}
