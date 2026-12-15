package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMonitorReportShowsMissingPublicationAndExactProposalLinks(t *testing.T) {
	const repository = "clwsgruk/snapforge"

	run := operation.Run{Repository: repository, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 3, JobID: 250}
	owner := &operation.ClaimOwner{Run: run, Ref: "refs/heads/main"}
	item := databranch.Operation{
		ID: "op-repair", Owner: owner, Kind: operation.KindRepair, Outcome: operation.OutcomeValidated,
		Subject: operation.Subject{Repository: "snapcrafters/example"}, Reason: "validated | patch",
	}
	baseSHA, forkSHA := strings.Repeat("b", 40), strings.Repeat("c", 40)

	var text strings.Builder

	report := ledger.MonitorReport{
		Run: run, DataSHA: strings.Repeat("a", 40), Operations: []databranch.Operation{item},
		Proposals: []databranch.PendingAction{{
			OperationID: item.ID, Repository: item.Subject.Repository, State: databranch.ActionPending,
			Review: &databranch.ProposalReview{BaseSHA: baseSHA, StagingCommitSHA: forkSHA, StagingRepository: "clwsgruk/example"},
		}},
		Receipts: map[string][]ledger.MonitorPhaseReceipt{item.ID: {{
			Path:    "runs/42/attempts/3/results/stage/op-repair.json",
			Receipt: databranch.ResultReceipt{Handoff: databranch.ResultHandoff{Phase: databranch.PhaseStage}, Outcome: operation.OutcomeSkippedNoWriteCredential},
		}}},
	}

	writeMonitorReport(&text, report, "https://dashboard.example/")

	for _, want := range []string{
		"No durable scan receipt",
		"https://github.com/clwsgruk/snapforge/actions/runs/42/job/250",
		"https://github.com/clwsgruk/example/compare/" + baseSHA + "..." + forkSHA,
		"https://dashboard.example/workflows/operations/op-repair?revision=" + strings.Repeat("a", 40),
		"Staging skipped-no-write-credential",
		"validated &#124; patch",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("report missing %q: %s", want, text.String())
		}
	}
}

func TestMonitorReportCommandRequiresClaimedPublications(t *testing.T) {
	const repository = "clwsgruk/snapforge"

	run := operation.Run{Repository: repository, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	at := time.Date(2026, time.December, 2, 7, 0, 0, 0, time.UTC)
	event, envelope, bundle := monitorScanFixture(t, run, at)

	dashboard, err := ledger.EmptyDashboard("fixture", at).Encode()
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name, summary string
		scan, plan    bool
	}{
		{"missing scan", "No durable scan receipt", false, true},
		{"missing plan", "No durable plan", true, false},
		{"no findings", "0 findings", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := &monitorCLIReader{files: map[string][]byte{"dashboard.json": dashboard}}
			if test.scan {
				reader.files["runs/42/attempts/1/scan/envelope.json"] = envelope
				reader.files["runs/42/attempts/1/scan/observations.zip"] = bundle
				reader.store(t, "runs/42/attempts/1/results/scan/op-scan-42.json", databranch.ResultReceipt{
					SchemaVersion: databranch.RecordSchemaVersion, EventID: event.EventID, Accepted: true, Outcome: event.Outcome,
					Handoff: databranch.ResultHandoff{
						ArtifactID: 9, PayloadDigest: operation.PayloadDigest(envelope), RunID: 42, RunAttempt: 1,
						Phase: databranch.PhaseScan, OperationID: event.OperationID,
					},
				})
			}

			if test.plan {
				reader.store(t, "runs/42/plan.json", databranch.MonitorPlan{
					Effects: databranch.Matrix{Include: []databranch.WorkItem{}}, Repairs: databranch.Matrix{Include: []databranch.WorkItem{}},
					SchemaVersion: databranch.RecordSchemaVersion, Owner: operation.ClaimOwner{Run: run, Ref: "refs/heads/main"},
				})
			}

			t.Setenv("GITHUB_STEP_SUMMARY", "")

			command := newMonitorReportCommand(testWorkerDependencies(reader, nil))
			command.SetArgs([]string{
				"--run-id", "42", "--run-attempt", "1", "--run-repository", repository,
				"--scan-attempt", "1", "--require-scan", "--require-plan",
			})

			var text strings.Builder
			command.SetOut(&text)
			command.SetErr(io.Discard)
			command.SilenceErrors, command.SilenceUsage = true, true

			err := command.ExecuteContext(t.Context())
			if (test.scan && test.plan && err != nil) || ((!test.scan || !test.plan) && !errors.Is(err, errMissingReportRecords)) ||
				!strings.Contains(text.String(), test.summary) {
				t.Fatalf("CLI error = %v, report = %s", err, text.String())
			}
		})
	}
}

func monitorScanFixture(t *testing.T, run operation.Run, at time.Time) (operation.Envelope, []byte, []byte) {
	t.Helper()

	repo := "snapcrafters/example"

	ref, member, err := operation.EncodeScanRepository(operation.RepositoryScan{
		Repository: repo, Complete: true,
		Observation: &observation.Observation{
			SchemaVersion: 3, RepositorySource: "Tokenator", Repositories: []string{repo}, CollectedAt: at.Format(time.RFC3339),
		},
	}, at)
	if err != nil {
		t.Fatal(err)
	}

	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-scan-42", OperationID: "op-scan-42",
		Run: &run, Kind: operation.KindScan, OccurredAt: at, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		ScanResult: &operation.ScanResult{
			ID: "scan-42", Inventory: operation.ScanInventory{
				Source: "https://github.com/snapcrafters/tokenator", FetchedAt: at, Digest: operation.PayloadDigest([]byte("inventory")),
			},
			ExpectedRepositories: []string{repo}, Repositories: []operation.ScanRepositoryRef{ref},
		},
	}

	envelope, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	var bundle bytes.Buffer

	w := zip.NewWriter(&bundle)

	entry, err := w.Create(ref.Path())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := entry.Write(member); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return event, envelope, bundle.Bytes()
}

type monitorCLIReader struct {
	fakeWorkerGitHub
	files map[string][]byte
}

const monitorFixtureSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func (*monitorCLIReader) Get(_ context.Context, path string, target any) error {
	switch {
	case strings.Contains(path, "/git/ref/"):
		return json.Unmarshal([]byte(`{"object":{"type":"commit","sha":"`+monitorFixtureSHA+`"}}`), target)
	case strings.Contains(path, "/commits/"):
		return json.Unmarshal([]byte(`{
			"sha":"`+monitorFixtureSHA+`","commit":{
				"author":{"email":"363120791+snapforge-publisher[bot]@users.noreply.github.com"},
				"committer":{"email":"noreply@github.com"},"verification":{"verified":true}
			},"author":{"id":363120791,"login":"snapforge-publisher[bot]","type":"Bot"},
			"committer":{"id":19864447,"login":"web-flow","type":"User"}
		}`), target)
	default:
		return json.Unmarshal([]byte(`{"total_count":0,"jobs":[]}`), target)
	}
}

func (r *monitorCLIReader) RawContents(_ context.Context, _, path, ref string) ([]byte, error) {
	if ref != monitorFixtureSHA {
		return nil, io.ErrUnexpectedEOF
	}

	if data := r.files[path]; data != nil {
		return data, nil
	}

	return nil, &api.HTTPError{StatusCode: http.StatusNotFound}
}

func (r *monitorCLIReader) store(t *testing.T, path string, data any) {
	t.Helper()

	payload, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}

	r.files[path] = payload
}

func TestMonitorReportTruncatesOnlyTheAttachment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summary")
	t.Setenv("GITHUB_STEP_SUMMARY", path)

	run := operation.Run{Repository: "owner/controller", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}

	scan := &operation.ScanResult{ExpectedRepositories: make([]string, 24000)}
	for i := range scan.ExpectedRepositories {
		scan.ExpectedRepositories[i] = "snapcrafters/example-with-a-long-name"
	}

	scan.ExpectedRepositories[len(scan.ExpectedRepositories)-1] = "snapcrafters/last"
	report := ledger.MonitorReport{Run: run, Scan: &operation.Envelope{Run: &run, ScanResult: scan}}

	var stdout strings.Builder
	if err := outputMonitorReport(&stdout, report, reportOptions{}, 0); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)

	const notice = "\nThe full report is available in this job's log.\n"

	prefix, found := strings.CutSuffix(string(data), notice)
	if err != nil || !found || !strings.HasSuffix(prefix, "|\n") || !strings.HasPrefix(stdout.String(), prefix) || !strings.Contains(stdout.String(), "snapcrafters/last") || strings.Contains(stdout.String(), notice) || len(data) > 1<<20 {
		t.Fatalf("attachment %d bytes, stdout %d bytes, error %v", len(data), stdout.Len(), err)
	}
}

func TestMonitorReportsWorkerFailureSuccessfully(t *testing.T) {
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	item := databranch.Operation{
		ID: "op-repair-test", Kind: operation.KindRepair, Owner: &operation.ClaimOwner{Run: run},
		Outcome: operation.OutcomeWorkerError, Reason: "Repair agent result missing",
	}
	receipt := ledger.MonitorPhaseReceipt{Receipt: databranch.ResultReceipt{Accepted: true, Outcome: item.Outcome}}
	report := ledger.MonitorReport{Run: run, Operations: []databranch.Operation{item}, Receipts: map[string][]ledger.MonitorPhaseReceipt{item.ID: {receipt}}}

	var summary strings.Builder
	if err := outputMonitorReport(&summary, report, reportOptions{}, 0); err != nil || !strings.Contains(summary.String(), "worker-error. Repair agent result missing") {
		t.Fatalf("report returned %v: %s", err, &summary)
	}
}
