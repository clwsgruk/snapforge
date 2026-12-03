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

	prefix := directScanPath(event.ScanResult.ID) + "/attempt-1/"
	for path, bytes := range files {
		data[prefix+path] = bytes
	}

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
		SchemaVersion: databranch.RecordSchemaVersion, Owner: *owner, Deferred: 2,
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
