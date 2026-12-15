package ledger

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var testPublishTime = time.Unix(1_700_010_000, 0).UTC()

func testOptions() Options {
	return Options{ApplicationVersion: "test", Now: func() time.Time { return testPublishTime }}
}

func testBase() State {
	return NewState(Head{CommitSHA: "base", TreeSHA: "tree"}, EmptyDashboard("test", testPublishTime.Add(-time.Hour)))
}

func reduceEvents(base State, events ...operation.Envelope) (Change, error) {
	state, err := cloneState(base)
	if err != nil {
		return Change{}, err
	}

	options := testOptions().withDefaults()

	r := reduction{state: state, changes: map[string]Record{}, options: options, now: options.Now()}
	for _, event := range events {
		if err := r.processEvent(event); err != nil {
			return Change{}, err
		}
	}

	return r.finish()
}

func applyChange(t testing.TB, base State, events ...operation.Envelope) (State, Change) {
	t.Helper()

	change, err := reduceEvents(base, events...)
	if err != nil {
		t.Fatal(err)
	}

	return advanceState(t, base, change), change
}

func advanceState(t testing.TB, base State, change Change) State {
	t.Helper()

	s, err := cloneState(base)
	if err != nil {
		t.Fatal(err)
	}

	s.Dashboard = change.Dashboard
	for _, record := range change.Records {
		if err := loadRecord(&s, record.Path, record.Content); err != nil {
			t.Fatalf("decode %s: %v", record.Path, err)
		}
	}

	return s
}

func testWorkerFailure() operation.Envelope {
	return operation.FailureRecord(operation.Expected{
		OperationID: "op-worker", Kind: operation.KindRepair, Run: operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		OccurredAt: testPublishTime, StepOutcome: operation.StepFailure,
	}, nil)
}

func TestPublicationRefreshesScheduleFromEarlierCheckpoint(t *testing.T) {
	base := testBase()
	base.Dashboard.Schedule = databranch.Schedule{
		Cron: "17 * * * *", Label: "hourly at :17 UTC, best effort", OverdueAfterSeconds: 7200,
	}
	base.Dashboard.LastCompletedScanAt = testPublishTime.Add(-3 * time.Hour)

	_, unchanged := applyChange(t, base)
	if !unchanged.Empty() || unchanged.Dashboard.Schedule != base.Dashboard.Schedule || !unchanged.Dashboard.ScanOverdue(testPublishTime) {
		t.Fatal("a no-op must preserve the previous schedule and its overdue window")
	}

	_, published := applyChange(t, base, testWorkerFailure())
	if published.Empty() || published.Dashboard.Schedule != databranch.MonitorSchedule() || published.Dashboard.ScanOverdue(testPublishTime) {
		t.Fatal("a new publication must advertise the current schedule and use its overdue window")
	}
}

func TestMissingTerminalRecordCannotBeReinitialized(t *testing.T) {
	t.Parallel()

	event := testWorkerFailure()
	base, _ := applyChange(t, testBase(), event)
	delete(base.Operations, event.OperationID)

	event.EventID += "-late"
	if change, err := reduceEvents(base, event); !errors.Is(err, ErrBindingConflict) || !change.Empty() {
		t.Fatalf("missing history: records=%d err=%v", len(change.Records), err)
	}
}

func TestEventConflictDoesNotReplaceOriginal(t *testing.T) {
	event := testWorkerFailure()
	event.Actor = operation.OperatorActor

	state, change := applyChange(t, testBase(), event)
	if got := state.Events[event.EventID].Entry.Actor; got != event.Actor {
		t.Fatalf("audit actor = %q, want %q", got, event.Actor)
	}

	if len(change.Records) != 2 || recordAt(change.Records, "events/").Path != "events/"+event.EventID+".json" {
		t.Fatalf("unexpected event and operation paths: %+v", change.Records)
	}

	conflict := event

	conflict.Reason += " changed"
	if _, err := reduceEvents(state, conflict); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("conflicting event error = %v", err)
	}

	_, replayed := applyChange(t, state, event)
	if !replayed.Empty() {
		t.Fatal("identical event changed records")
	}
}

func TestGenericFailureCannotReplaceTerminalEvent(t *testing.T) {
	t.Parallel()

	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	success := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-repair-success", OperationID: "op-repair", Kind: operation.KindRepair,
		Run: &run, RepairIteration: 1, Status: operation.StatusSucceeded, Outcome: operation.OutcomeValidated,
		OccurredAt: time.Unix(1_700_000_000, 0).UTC(),
		Evidence: []operation.EvidenceRef{{
			Name: "patch", Digest: "sha256:" + strings.Repeat("a", 64), RunID: 42, RunAttempt: 1,
			ExpiresAt: time.Unix(1_800_000_000, 0).UTC(), Redacted: true,
		}},
	}
	failure := success
	failure.EventID = "evt-late-failure"
	failure.Status = operation.StatusFailed
	failure.Outcome = operation.OutcomeWorkerError
	failure.OperatorRetryAllowed = true
	failure.OccurredAt = success.OccurredAt.Add(time.Minute)
	failure.Evidence = nil

	state, _ := applyChange(t, testBase(), success, failure)
	if state.Dashboard.Operations[0].Status != operation.StatusSucceeded || state.Dashboard.Operations[0].Outcome != operation.OutcomeValidated {
		t.Fatalf("late failure replaced terminal event: %+v", state.Dashboard.Operations[0])
	}

	if receipt := state.Events[failure.EventID]; receipt.Accepted || receipt.Entry.Action != "terminal-event-protected" {
		t.Fatal("late generic failure was not recorded as a protected, deduplicated no-op")
	}

	_, duplicated := applyChange(t, state, failure)
	if !duplicated.Empty() {
		t.Fatal("identical protected event wrote new records after reload")
	}

	failure.Reason = "different worker detail"
	if _, err := reduceEvents(state, failure); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("protected event identity changed after reload: %v", err)
	}
}
