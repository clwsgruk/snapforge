package ledger

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestAutomaticEffectRequiresConfirmedCoverageAndOneAdmission(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.Integers[int64](1, 1000))
		observed := testPublishTime.Add(-time.Hour)

		const (
			repository = "snapcrafters/project"
			findingID  = "finding-run"
		)

		find := observation.Finding{
			ID: findingID, Repository: repository, Kind: "failed-run", Status: observation.FindingOpen,
			SourceURL:   fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/1", repository, id+1000),
			FirstSeenAt: observed, LastSeenAt: observed,
		}
		batch, coverage := testScanEvents(id, repository, observed, []observation.Finding{find})
		item := &batch.ScanBatch.Repositories[0]
		item.Observation.FailedRuns[0].Attempt = 1
		item.Observation.FailedRuns[0].HeadSHA = strings.Repeat("a", 40)
		item.Observation.FailedRuns[0].Status = "completed"
		item.Observation.FailedRuns[0].Conclusion = "failure"
		item.Classifications = []observation.Classification{{
			ID: "classification-one", Repository: repository, FindingID: findingID, CreatedAt: observed,
			Disposition: observation.Transient, Authoritative: true,
		}}

		digest, err := batch.ScanBatch.Digest()
		if err != nil {
			ht.Fatalf("scan digest: %v", err)
		}

		coverage.Scan.Batches[0].ResultDigest = digest
		operationID, requestID := operation.AutomaticEffectIDs(repository, findingID)

		state, _ := applyChange(ht, testBase(), batch)
		if _, exists := state.Operations[operationID]; exists {
			ht.Fatal("unpublished scan reserved a target effect")
		}

		state, _ = applyChange(ht, state, coverage)

		reserved := state.Operations[operationID].Operation
		if reserved.Intent == nil || reserved.Intent.Action != operation.ActionRerun || reserved.RequestID != requestID ||
			reserved.Lineage.ParentOperationID != coverage.OperationID || reserved.Status != operation.StatusPending {
			ht.Fatalf("expected a pending automatic rerun: %+v", reserved)
		}

		run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.AutomaticEffectWorkflow, ID: 2000, Attempt: 1}
		admission := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-auto-admit", OperationID: operationID,
			RequestID: requestID, Kind: operation.KindApply, Status: operation.StatusRunning, Intent: reserved.Intent,
			Actor: operation.AutomaticRepairActor, Run: &run, OccurredAt: testPublishTime,
			Subject: reserved.Subject, Lineage: reserved.Lineage,
		}
		skip := admission
		skip.EventID, skip.Status, skip.Outcome = "evt-auto-skip", operation.StatusSkipped, operation.OutcomeSkippedNoWriteCredential

		_, unadmitted := applyChange(ht, state, skip)
		if len(unadmitted.Dashboard.Quarantined) != 1 {
			ht.Fatal("unadmitted outcome was accepted")
		}

		state, _ = applyChange(ht, state, admission)
		if actual := state.Operations[operationID].Operation; actual.Status != operation.StatusRunning || len(actual.Phases) != 1 {
			ht.Fatalf("expected one registered run: %+v", actual)
		}

		duplicate := admission
		duplicate.EventID = "evt-auto-later-admission"
		other := run
		other.ID++
		duplicate.Run = &other

		_, competing := applyChange(ht, state, duplicate)
		if len(competing.Dashboard.Quarantined) != 1 {
			ht.Fatal("a second run obtained write authority")
		}

		recorder := operation.Run{Repository: run.Repository, Workflow: "sweep.yml", ID: 3010, Attempt: 1}

		fallback, err := operation.RecoveredRecord(operation.Expected{
			OperationID: operationID, Kind: operation.KindApply, Run: run, RecordedBy: &recorder,
			Subject: reserved.Subject, Lineage: reserved.Lineage, RequestID: requestID, OccurredAt: testPublishTime.Add(time.Minute),
		}, operation.OutcomeInterrupted, "")
		if err != nil {
			ht.Fatalf("automatic recovery envelope: %v", err)
		}

		unregistered := fallback
		unregistered.EventID = "evt-auto-unregistered-recovery"
		rerun := run
		rerun.Attempt++
		unregistered.Run = &rerun

		_, wrongRecovery := applyChange(ht, state, unregistered)
		if len(wrongRecovery.Dashboard.Quarantined) != 1 {
			ht.Fatal("unregistered recovery did not quarantine")
		}

		state, _ = applyChange(ht, state, fallback)
		if got := state.Operations[operationID]; got.Operation.Outcome != operation.OutcomeInterrupted ||
			got.TerminalRecovery == nil || *got.TerminalRecovery != run {
			ht.Fatalf("exact admitted recovery was not projected: %+v", got)
		}

		skip.OccurredAt = skip.OccurredAt.Add(time.Second)

		state, _ = applyChange(ht, state, skip)
		if actual := state.Operations[operationID].Operation; actual.Outcome != skip.Outcome || len(actual.Receipts) != 0 {
			ht.Fatalf("no PAT should only record a skip: %+v", actual)
		}
	})
}

func TestAutomaticEffectTitleRequiresExactActionsBot(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		subject := operation.Subject{Repository: "snapcrafters/project", FindingID: "finding-one", ActionID: "action-one"}
		id, req := operation.AutomaticEffectIDs(subject.Repository, subject.FindingID)
		intent := operation.NewIntent(operation.ActionRerun, subject.ActionID, "binding-one", "")
		binding := operation.AutomaticEffectBinding{
			OperationID: id, RequestID: req, Subject: subject,
			Lineage: operation.Lineage{ParentOperationID: "op-scan-114"}, IntentDigest: intent.Digest(),
		}

		title, err := binding.RunName()
		if err != nil {
			ht.Fatalf("run title: %v", err)
		}

		run := ActionsRun{
			Workflow: operation.AutomaticEffectWorkflow, DisplayTitle: title, Event: "workflow_dispatch",
			Actor: operation.AutomaticRepairActor, ActorID: operation.AutomaticRepairActorID,
			TriggeringActor: operation.AutomaticRepairActor, TriggeringActorID: operation.AutomaticRepairActorID,
		}

		expected, err := expectedForRun(run)
		if err != nil || expected.Subject != subject || expected.RequestID != req || expected.IntentDigest != intent.Digest() {
			ht.Fatalf("expected canonical binding, got %+v, %v", expected, err)
		}

		switch hegel.Draw(ht, hegel.Integers(0, 5)) {
		case 0:
			run.Actor = operation.OperatorBot
		case 1:
			run.ActorID++
		case 2:
			run.TriggeringActor = operation.OperatorBot
		case 3:
			run.TriggeringActorID++
		case 4:
			run.DisplayTitle = strings.Replace(title, "snapcrafters/project", "snapcrafters/other", 1)
		case 5:
			run.Event = "workflow_call"
		}

		if _, err := expectedForRun(run); err == nil {
			ht.Fatalf("invalid automatic effect producer was accepted: %+v", run)
		}
	})
}

func TestWorkflowDisableEpisodes(t *testing.T) {
	workflow := observation.Workflow{
		Repository: "snapcrafters/example", ID: 123, State: "disabled_inactivity",
		URL: "https://github.com/snapcrafters/example/blob/main/.github/workflows/check.yml",
	}

	base := observation.Finding{
		ID: "finding-a", Kind: observation.WorkflowInactivity, Fingerprint: workflow.InactivityFingerprint(),
		Repository: workflow.Repository, SourceURL: workflow.URL, Status: observation.FindingOpen,
	}
	if id := inactivityEpisode(base, []observation.Finding{base}); id != base.ID {
		t.Fatalf("ongoing inactivity changed ID to %s", id)
	}

	previous := base
	previous.Status, previous.ResolvedAt = observation.FindingResolved, testPublishTime
	next := base

	next.ID = inactivityEpisode(base, []observation.Finding{previous})
	if next.ID == base.ID || inactivityEpisode(base, []observation.Finding{previous, next}) != next.ID {
		t.Fatal("expected a new stable finding after observed reactivation")
	}
}
