package ledger

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMonitorReportUsesOnlyOwnScanPlanAndReceipts(t *testing.T) {
	event, files := directScanFixture(t, 42, 1, "snapcrafters/repository", testPublishTime.Add(-time.Minute))
	run := *event.Run
	run.Attempt = 3
	owner := directOwner(*event.Run)
	item := databranch.Operation{
		ID: "op-report-repair", Kind: operation.KindRepair, Owner: owner,
		Subject: operation.Subject{Repository: "snapcrafters/repository", FindingID: "finding-source-defect"},
		Outcome: operation.OutcomeValidated, Status: operation.StatusSucceeded,
		Phases: []databranch.Phase{
			{Run: *event.Run, Status: databranch.PhaseSuccess},
			{Run: operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: 2}, Step: "staging", Status: databranch.PhaseSkipped},
		},
	}
	elsewhere := item
	elsewhere.ID = "op-other"
	elsewhere.Owner = directOwner(operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: 43, Attempt: 1})
	data := map[string][]byte{}

	ref := event.ScanResult.Repositories[0]
	data[databranch.ScanEnvelopePath(run.ID, 1)] = files["envelope.json"]
	data[databranch.ScanObservationsPath(run.ID, 1)] = encodeTestArchive(t, map[string][]byte{ref.Path(): files[ref.Path()]})

	put := func(path string, value any) {
		t.Helper()

		bytes, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}

		data[path] = bytes
	}

	scan := databranch.ResultHandoff{
		RunID: 42, RunAttempt: 1, Phase: databranch.PhaseScan, OperationID: event.OperationID,
		ArtifactID: 10, PayloadDigest: operation.PayloadDigest(files["envelope.json"]),
	}
	put(scan.ReceiptPath(), databranch.ResultReceipt{SchemaVersion: databranch.RecordSchemaVersion, Handoff: scan, EventID: event.EventID, Accepted: true, Outcome: event.Outcome})
	put("runs/42/plan.json", databranch.MonitorPlan{
		SchemaVersion: databranch.RecordSchemaVersion, Owner: *owner, Deferred: 2, Effects: databranch.Matrix{Include: []databranch.WorkItem{}},
		Repairs: databranch.Matrix{Include: []databranch.WorkItem{{ID: item.ID, Repository: item.Subject.Repository, Route: "repair"}}},
	})

	stage := scan
	stage.RunAttempt, stage.Phase, stage.OperationID = 2, databranch.PhaseStage, item.ID
	put(stage.ReceiptPath(), databranch.ResultReceipt{SchemaVersion: databranch.RecordSchemaVersion, Handoff: stage, EventID: "evt-staged", Accepted: true, Outcome: operation.OutcomeSkippedNoWriteCredential})

	dashboard := databranch.Dashboard{Operations: []databranch.Operation{elsewhere, item}}

	var reads []string

	report, err := ReadMonitorReport(run, 1, strings.Repeat("a", 40), dashboard, func(path string) ([]byte, error) {
		reads = append(reads, path)

		return data[path], nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if report.Scan.Run.Attempt != 1 || report.Plan.Deferred != 2 || report.FindingCount != 1 ||
		len(report.Operations) != 1 || report.Operations[0].ID != item.ID || len(report.Receipts[item.ID]) != 1 ||
		report.Receipts[item.ID][0].Receipt.Outcome != operation.OutcomeSkippedNoWriteCredential {
		t.Fatalf("report = %+v", report)
	}

	if slices.ContainsFunc(reads, func(path string) bool { return strings.Contains(path, elsewhere.ID) }) {
		t.Fatalf("read unrelated record: %v", reads)
	}
}

func TestMonitorReportLinksExactAttemptJobs(t *testing.T) {
	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	report := MonitorReport{Run: run}

	reader := &claimJobFixture{jobName: "Repair example [op-reserved] / Repair [op-reserved]"}
	if issues := report.ReadJobLinks(t.Context(), reader); issues != 0 {
		t.Fatalf("job lookups unavailable = %d", issues)
	}

	if got := report.LinkedJob(run, "Repair [op-reserved]"); got.JobID != 202 {
		t.Fatalf("exact job = %+v", got)
	}

	run.Attempt++
	if got := report.LinkedJob(run, "Repair [op-reserved]"); got.JobID != 0 {
		t.Fatalf("job crossed attempt boundary = %+v", got)
	}
}

func TestMonitorScanReportRejectsMismatchedArchiveAndReceipt(t *testing.T) {
	event, files := directScanFixture(t, 42, 1, "snapcrafters/repository", testPublishTime)
	run := *event.Run
	source := files["envelope.json"]
	ref := event.ScanResult.Repositories[0]
	bundle := encodeTestArchive(t, map[string][]byte{ref.Path(): files[ref.Path()]})
	want := databranch.ResultHandoff{Phase: databranch.PhaseScan, OperationID: event.OperationID, RunID: run.ID, RunAttempt: run.Attempt}
	want.ArtifactID, want.PayloadDigest = 7, operation.PayloadDigest(source)

	for _, test := range []string{"format", "run", "attempt", "event", "outcome", "missing archive"} {
		t.Run(test, func(t *testing.T) {
			receipt := databranch.ResultReceipt{SchemaVersion: databranch.RecordSchemaVersion, Handoff: want, EventID: event.EventID, Accepted: true, Outcome: event.Outcome}
			payload, archive := source, bundle

			switch test {
			case "event":
				receipt.EventID = "evt-other"
			case "outcome":
				receipt.Outcome = operation.OutcomeScanIncomplete
			case "format":
				payload = append([]byte("\n"), payload...)
			case "run":
				_, other := directScanFixture(t, run.ID+1, run.Attempt, ref.Repository, testPublishTime)
				payload = other["envelope.json"]
				receipt.Handoff.PayloadDigest = operation.PayloadDigest(payload)
			case "attempt":
				_, other := directScanFixture(t, run.ID, run.Attempt+1, ref.Repository, testPublishTime)
				payload = other["envelope.json"]
				receipt.Handoff.PayloadDigest = operation.PayloadDigest(payload)
			case "missing archive":
				archive = nil
			}

			stored, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}

			data := map[string][]byte{
				want.ReceiptPath(): stored,
				databranch.ScanEnvelopePath(run.ID, run.Attempt):     payload,
				databranch.ScanObservationsPath(run.ID, run.Attempt): archive,
			}

			report := MonitorReport{Run: run}
			if err := report.readScan(run.Attempt, func(path string) ([]byte, error) { return data[path], nil }); err == nil || report.Scan != nil {
				t.Fatalf("accepted inconsistent report with %s: %+v", test, report)
			}
		})
	}
}
