package operation

import (
	"strconv"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestRecoverClaimProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := Run{Repository: "clwsgruk/snapforge", Workflow: MonitorWorkflow, ID: hegel.Draw(ht, hegel.Integers[int64](1, 1<<53)), Attempt: hegel.Draw(ht, hegel.Integers(1, 20))}
		recorder := Run{Repository: run.Repository, Workflow: MaintenanceWorkflow, ID: run.ID + 1, Attempt: 1}
		outcome := hegel.Draw(ht, hegel.SampledFrom([]Outcome{OutcomeCancelled, OutcomeTimedOut, OutcomeInterrupted, OutcomeUnknown}))
		text, secret := drawSecret(ht)
		expected := Expected{
			OperationID: "op-repair-test", Kind: KindRepair, Run: run, RecordedBy: &recorder, RepairIteration: 2,
			Subject: Subject{Repository: "snapcrafters/example", FindingID: "finding-1"}, OccurredAt: drawInstant(ht),
		}

		event, err := RecoverClaim(expected, outcome, RecoveryRepair, hegel.Draw(ht, hegel.Text().MaxSize(50))+" "+text)
		if err != nil {
			ht.Fatalf("RecoverClaim(): %v", err)
		}

		if event.Status != outcome.Status() || event.Outcome != outcome || event.Run == nil || *event.Run != run ||
			event.RecordedBy == nil || *event.RecordedBy != recorder || event.RepairIteration != 2 {
			ht.Fatalf("recovered binding = %+v", event)
		}

		if strings.Contains(event.Reason, secret) || !strings.Contains(event.Reason, runURLForTest(run)) {
			ht.Fatalf("recovered reason %q leaks a secret or omits the run link", event.Reason)
		}

		replayed, err := RecoverClaim(expected, outcome, RecoveryRepair, "different diagnostic detail")
		if err != nil || replayed.EventID != event.EventID {
			ht.Fatalf("recovery event ID is not deterministic: %q then %q, %v", event.EventID, replayed.EventID, err)
		}

		if _, err := RecoverClaim(expected, OutcomeWorkerError, RecoveryRepair, ""); err == nil {
			ht.Fatal("generic worker-error was accepted as an observed recovery outcome")
		}
	})
}

func runURLForTest(run Run) string {
	return "https://github.com/" + run.Repository + "/actions/runs/" + strconv.FormatInt(run.ID, 10) + "/attempts/" + strconv.Itoa(run.Attempt)
}

func TestRecoveredEnvelopeRejectsOtherOutcomesAndPublishedSections(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := Run{Repository: "clwsgruk/snapforge", Workflow: MonitorWorkflow, ID: 42, Attempt: 1}
		recorder := Run{Repository: run.Repository, Workflow: MaintenanceWorkflow, ID: 99, Attempt: 1}
		expected := Expected{
			OperationID: "op-repair-42", Kind: KindRepair, Run: run, RecordedBy: &recorder, OccurredAt: drawInstant(ht),
			Subject: Subject{Repository: "snapcrafters/example", FindingID: "finding-1"}, RepairIteration: 3,
		}

		event, err := RecoverClaim(expected, OutcomeUnknown, RecoveryRepair, "")
		if err != nil {
			ht.Fatalf("RecoverClaim(): %v", err)
		}

		for _, outcome := range sortedOutcomes() {
			if recoveredOutcome(outcome) {
				continue
			}

			mutated := event

			mutated.Outcome, mutated.Status, mutated.OperatorRetryAllowed = outcome, outcome.Status(), false
			if err := mutated.Validate(); err == nil {
				ht.Fatalf("recovery accepted non-recovery outcome %q", outcome)
			}
		}

		for _, addSection := range []func(*Envelope){
			func(e *Envelope) { e.ScanResult = &ScanResult{} },
			func(e *Envelope) { e.PublicEvidence = []PublicEvidenceRef{{}} },
			func(e *Envelope) { e.Classification = &ClassificationResult{} },
			func(e *Envelope) { e.Measure = &Measure{} },
			func(e *Envelope) { e.Intent = &Intent{} },
			func(e *Envelope) { e.Receipt = &EffectReceipt{} },
			func(e *Envelope) { e.RepairAttempts = []RepairAttemptSummary{{Iteration: 1}} },
			func(e *Envelope) { e.Evidence = []EvidenceRef{{}} },
		} {
			mutated := event
			addSection(&mutated)

			if err := mutated.Validate(); err == nil || !strings.Contains(err.Error(), "cannot include result sections or evidence") {
				ht.Fatalf("recovery did not reject a result payload: %v", err)
			}
		}
	})
}
