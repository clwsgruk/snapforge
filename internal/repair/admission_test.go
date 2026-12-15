package repair

import (
	"errors"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepairAdmissionBindsPendingOperationIdentity(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		binding := AdmissionBinding{
			OperationID: "op-repair-test",
			Subject:     operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-test"},
		}
		binding.RequestID = "req-" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,30}`, true))
		binding.RepairIteration = hegel.Draw(ht, hegel.Integers[int](0, operation.MaxRepairIterations-1))
		binding.Lineage.ParentOperationID = "op-repair-predecessor"
		pending := databranch.Operation{
			ID: binding.OperationID, Kind: operation.KindRepair, Status: operation.StatusPending,
			Subject: binding.Subject, Lineage: binding.Lineage, RequestID: binding.RequestID,
			Budget: &databranch.RepairBudget{UsedIterations: binding.RepairIteration},
		}

		dashboard := databranch.Dashboard{Operations: []databranch.Operation{pending}}
		if !binding.Pending(dashboard) {
			ht.Fatal("matching operation was not admitted")
		}

		switch hegel.Draw(ht, hegel.Integers[int](0, 5)) {
		case 0:
			binding.RequestID += "-old"
		case 1:
			binding.Subject.FindingID += "-other"
		case 2:
			binding.Subject.Repository = "example/other"
		case 3:
			binding.RepairIteration++
		case 4:
			binding.Lineage.RetryOf = "op-repair-other"
		case 5:
			dashboard.Operations[0].Status = operation.StatusSucceeded
		}

		if binding.Pending(dashboard) {
			ht.Fatal("mismatched or terminal operation admitted")
		}
	}, hegel.WithTestCases(40))
}

func TestAutomaticRepairBindsExactObservationAndLatestClassification(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		head := hegel.Draw(ht, hegel.FromRegex(`[a-f0-9]{40}`, true))
		dashboard, owner, id := automaticClaim(head)
		finding, previous, run := dashboard.Findings[0], dashboard.Classifications[0], dashboard.Observations.FailedRuns[0]

		_, binding, err := claimedRepairRequest(dashboard, owner, id, "")
		if err != nil {
			ht.Fatal(err)
		}

		evidence, err := binding.Evidence(dashboard)
		if err != nil || evidence.Finding != finding || evidence.Classification.ID != previous.ID ||
			evidence.FailedHeadSHA != head || evidence.WorkflowPath != run.Path {
			ht.Fatalf("exact observation and source defect were not bound: %+v, %v", evidence, err)
		}

		dashboard.Observations.FailedRuns[0].Attempt++
		if _, err := binding.Evidence(dashboard); err == nil {
			ht.Fatal("a different observed attempt was admitted")
		}

		dashboard.Observations.FailedRuns[0].Attempt--

		dashboard.LastScan.ID = "scan-5"
		if _, err := binding.Evidence(dashboard); err == nil {
			ht.Fatal("older scan coverage remained eligible")
		}

		dashboard.LastScan.ID = finding.ObservationRef

		dashboard.Coverage[0].Stale = true
		if _, err := binding.Evidence(dashboard); err == nil {
			ht.Fatal("stale coverage remained eligible")
		}

		dashboard.Coverage[0].Stale = false

		newer := previous
		newer.CreatedAt = previous.CreatedAt.Add(time.Second)
		newer.Authoritative = hegel.Draw(ht, hegel.Booleans())

		newer.Disposition = observation.Transient
		if !newer.Authoritative {
			newer.Disposition = observation.NonTransient
		}

		dashboard.Classifications = append(dashboard.Classifications, newer)
		if _, err := binding.Evidence(dashboard); err == nil {
			ht.Fatal("kept an older source-defect classification over the latest revision")
		}
	}, hegel.WithTestCases(1000))
}

func automaticClaim(head string) (databranch.Dashboard, operation.Run, string) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	failure := observation.WorkflowRun{
		Repository: "snapcrafters/example", ID: 3, Attempt: 1,
		HeadSHA: head, WorkflowKind: "native", Path: ".github/workflows/test.yml",
	}
	finding := observation.Finding{
		ID: "finding-test", Repository: failure.Repository, Kind: "failed-run", Status: observation.FindingOpen,
		SourceURL: failure.AttemptURL(), Fingerprint: "failed-run:native:" + failure.HeadSHA, ObservationRef: "scan-21", LastSeenAt: now,
	}
	classification := observation.Classification{
		ID: "classification-test", Repository: finding.Repository, FindingID: finding.ID,
		Authoritative: true, Disposition: observation.NonTransient, CreatedAt: now,
	}
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 21, Attempt: 1}
	id := operation.AutomaticRepairID(finding.Repository, finding.ID)
	dashboard := databranch.Dashboard{
		Operations: []databranch.Operation{{
			ID: id, Kind: operation.KindRepair, Status: operation.StatusPending,
			Subject:           operation.Subject{Repository: finding.Repository, FindingID: finding.ID},
			Owner:             &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"},
			Budget:            &databranch.RepairBudget{MaxIterations: 3},
			RepairObservation: &databranch.RepairObservation{ObservationRef: finding.ObservationRef, ObservedAt: now, ClassificationID: classification.ID},
		}},
		Findings: []observation.Finding{finding}, Classifications: []observation.Classification{classification},
		LastScan: &databranch.Scan{ID: finding.ObservationRef, Status: databranch.ScanComplete},
		Coverage: []databranch.RepositoryCoverage{{Repository: finding.Repository, ScanID: finding.ObservationRef, CollectedAt: now}},
	}
	dashboard.Observations.FailedRuns = []observation.WorkflowRun{failure}

	return dashboard, run, id
}

func TestAutomaticRepairRechecksOpenPR(t *testing.T) {
	d, run, id := automaticClaim(workerRequestFixture().BaseSHA)

	_, binding, err := claimedRepairRequest(d, run, id, "")
	if err != nil {
		t.Fatal(err)
	}

	d.Operations = append(d.Operations, databranch.Operation{
		ID: "op-apply", Kind: operation.KindApply, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		Subject: binding.Subject, Intent: &operation.Intent{Action: operation.ActionApprove},
		Receipts: []operation.EffectReceipt{{
			Effect: operation.EffectPullRequest, Repository: binding.Subject.Repository,
			Number: 42, URL: "https://github.com/snapcrafters/example/pull/42", RecordedAt: d.Coverage[0].CollectedAt,
		}},
	})

	d.Observations.PullRequests = []observation.PullRequest{{Repository: binding.Subject.Repository, Number: 42}}
	if _, err := binding.Evidence(d); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("open repair PR ignored: %v", err)
	}

	d.Observations.PullRequests = nil
	if _, err := binding.Evidence(d); err != nil {
		t.Fatalf("closed PR blocked automatic repair: %v", err)
	}
}

func TestInlineAdmissionReadsClaimAndRejectsChangedObservation(t *testing.T) {
	dashboard, run, id := automaticClaim(workerRequestFixture().BaseSHA)
	finding, failure := dashboard.Findings[0], dashboard.Observations.FailedRuns[0]

	request, binding, err := claimedRepairRequest(dashboard, run, id, "")
	if err != nil || request.Finding.ID != finding.ID || request.Finding.Repository != finding.Repository {
		t.Fatalf("claim was not loaded from published state: %+v, %v", request, err)
	}

	if evidence, err := binding.Evidence(dashboard); err != nil || evidence.FailedHeadSHA != failure.HeadSHA {
		t.Fatalf("published observation was not accepted: %+v, %v", evidence, err)
	}

	changed := run

	changed.ID++
	if _, _, err := claimedRepairRequest(dashboard, changed, id, ""); err == nil {
		t.Fatal("unrelated run was allowed to use the claim")
	}

	rerun := run

	rerun.Attempt++
	if _, _, err := claimedRepairRequest(dashboard, rerun, id, ""); err == nil {
		t.Fatal("later run attempt was allowed to repeat agent work")
	}

	retry := dashboard.Operations[0]
	retry.RequestID = "req-explicit-retry"

	retry.ID, err = operation.RepairIDForRequest(operation.ActionRetry, retry.RequestID)
	if err != nil {
		t.Fatal(err)
	}

	retry.Lineage.RetryOf = id
	retry.Owner = &operation.ClaimOwner{Run: operation.Run{
		Repository: run.Repository, Workflow: "decision.yml", ID: 22, Attempt: 1,
	}, Ref: "refs/heads/main"}

	dashboard.Operations = append(dashboard.Operations, retry)
	if _, err := binding.Evidence(dashboard); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("automatic worker ignored an active operator retry: %v", err)
	}

	if admitted, _, err := claimedRepairRequest(dashboard, retry.Owner.Run, retry.ID, ""); err != nil || admitted.Lineage.RetryOf != id {
		t.Fatalf("fresh explicit retry was not admitted: %+v, %v", admitted, err)
	}

	dashboard.Operations[1].Status = operation.StatusFailed
	if _, err := binding.Evidence(dashboard); err != nil {
		t.Fatalf("finished retry blocked automatic worker: %v", err)
	}

	dashboard.Operations = append(dashboard.Operations, databranch.Operation{
		Kind: operation.KindDecision, Outcome: operation.OutcomeDismissed, Subject: binding.Subject,
	})
	if _, err := binding.Evidence(dashboard); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("automatic worker accepted a claim dismissed after planning: %v", err)
	}

	dashboard.Operations[1] = retry

	_, explicit, err := claimedRepairRequest(dashboard, retry.Owner.Run, retry.ID, "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := explicit.Evidence(dashboard); err != nil {
		t.Fatalf("dismissal affected an explicit retry: %v", err)
	}

	dashboard.Operations = dashboard.Operations[:1]

	dashboard.Classifications[0].ID = "classification-replaced"
	if _, err := binding.Evidence(dashboard); err == nil {
		t.Fatal("replacement classification was accepted")
	}
}

func TestAutomaticRepairRequiresPublishedObservation(t *testing.T) {
	d, run, id := automaticClaim(workerRequestFixture().BaseSHA)

	d.Operations[0].RepairObservation = nil
	if _, _, err := claimedRepairRequest(d, run, id, ""); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("missing observation: %v", err)
	}
}
