package collection

import (
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestMissingBatchPreservesPreviousFindingThroughLedger(t *testing.T) {
	manifest := twoBatchManifest(t)
	returned := archivedArtifact(t, manifest, "batch-0001", 1)
	run := reconcileTestRun(1)

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: []BatchArtifact{returned}, Run: run})
	if err != nil {
		t.Fatalf("reconcile missing batch: %v", err)
	}

	coverage, err := BuildCoverageEnvelope(reconciliation, run, time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build coverage envelope: %v", err)
	}

	previousTime := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	dashboard := ledger.EmptyDashboard("test", previousTime)
	dashboard.Observations.CollectedAt = previousTime.Format(time.RFC3339)
	dashboard.Observations.Repositories = []string{"snapcrafters/beta"}
	dashboard.Observations.FailedRuns = []observation.WorkflowRun{{
		Repository: "snapcrafters/beta", ID: 1, Name: "Previous failure", Role: "release",
		Status: "completed", Conclusion: "failure", Attempt: 1, HeadSHA: "0123456789012345678901234567890123456789",
	}}
	fingerprint := "failed-run:release:previous"
	dashboard.Findings = []harness.Finding{{
		ID: findingIdentifier("snapcrafters/beta", fingerprint), Repository: "snapcrafters/beta", Kind: "failed-run",
		Fingerprint: fingerprint, Status: harness.FindingOpen, Summary: "Previous failure",
		SourceURL: "https://github.com/snapcrafters/beta/actions/runs/1/attempts/1", ObservationRef: "scan-old",
		FirstSeenAt: previousTime, LastSeenAt: previousTime,
	}}
	dashboard.Coverage = []snapshot.RepositoryCoverage{{Repository: "snapcrafters/beta", CollectedAt: previousTime, ScanID: "scan-old"}}
	base := ledger.NewState(ledger.Head{CommitSHA: "base", TreeSHA: "tree"}, dashboard)

	change, err := ledger.Apply(base, []operation.Envelope{returned.Envelope, coverage}, ledger.Options{
		ApplicationVersion: "test",
		Now:                func() time.Time { return time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("apply scan with missing batch: %v", err)
	}

	if !slices.ContainsFunc(change.Dashboard.Findings, func(finding harness.Finding) bool {
		return finding.Repository == "snapcrafters/beta" && finding.Status == harness.FindingOpen && finding.LastSeenAt.Equal(previousTime)
	}) {
		t.Fatalf("missing batch resolved or rewrote the previous finding: %#v", change.Dashboard.Findings)
	}

	if !slices.ContainsFunc(change.Dashboard.Observations.FailedRuns, func(run observation.WorkflowRun) bool {
		return run.Repository == "snapcrafters/beta" && run.Name == "Previous failure"
	}) {
		t.Fatalf("missing batch replaced the previous observation: %#v", change.Dashboard.Observations.FailedRuns)
	}

	if !slices.ContainsFunc(change.Dashboard.Coverage, func(coverage snapshot.RepositoryCoverage) bool {
		return coverage.Repository == "snapcrafters/alpha" && coverage.ScanID == manifest.ScanID && !coverage.Stale
	}) || !slices.Contains(change.Dashboard.Observations.Repositories, "snapcrafters/alpha") {
		t.Fatalf("returned alpha batch was not applied: coverage=%#v observations=%#v", change.Dashboard.Coverage, change.Dashboard.Observations)
	}
}

func TestOlderScanDoesNotReplaceNewerResult(t *testing.T) {
	olderTime := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	newerTime := olderTime.Add(time.Hour)
	olderRun := reconcileTestRun(1)
	newerRun := reconcileTestRun(1)
	newerRun.ID = 101

	olderManifest, olderArtifact := artifactAtTime(t, olderRun, olderTime)
	newerManifest, newerArtifact := artifactAtTime(t, newerRun, newerTime)
	olderCoverage := coverageAtTime(t, olderManifest, olderArtifact, olderTime)
	newerCoverage := coverageAtTime(t, newerManifest, newerArtifact, newerTime)
	base := ledger.NewState(ledger.Head{CommitSHA: "base", TreeSHA: "tree"}, ledger.EmptyDashboard("test", olderTime.Add(-time.Hour)))
	options := ledger.Options{ApplicationVersion: "test", Now: func() time.Time { return newerTime.Add(time.Hour) }}

	newerChange, err := ledger.Apply(base, []operation.Envelope{newerArtifact.Envelope, newerCoverage}, options)
	if err != nil {
		t.Fatalf("apply newer scan: %v", err)
	}

	afterNewer := ledger.NewState(base.Head, newerChange.Dashboard)

	olderChange, err := ledger.Apply(afterNewer, []operation.Envelope{olderArtifact.Envelope, olderCoverage}, options)
	if err != nil {
		t.Fatalf("apply older scan after newer: %v", err)
	}

	if !slices.ContainsFunc(olderChange.Dashboard.Coverage, func(coverage snapshot.RepositoryCoverage) bool {
		return coverage.Repository == "snapcrafters/alpha" && coverage.ScanID == operation.ScanIDForRun(newerRun.ID) && coverage.CollectedAt.Equal(newerTime)
	}) {
		t.Fatalf("older scan replaced newer coverage: %#v", olderChange.Dashboard.Coverage)
	}
}

func artifactAtTime(t *testing.T, run operation.Run, collectedAt time.Time) (Manifest, BatchArtifact) {
	t.Helper()

	manifest, err := NewManifest(DiscoverRequest{ScanID: operation.ScanIDForRun(run.ID), FetchedAt: collectedAt.Add(-time.Minute)},
		DefaultTokenatorRepository, DefaultTokenatorPath, []byte("org: snapcrafters\nrepos:\n  - name: alpha\n"))
	if err != nil {
		t.Fatalf("build timestamp manifest: %v", err)
	}

	service := New(observationGateway{}, nil)
	service.now = func() time.Time { return collectedAt }

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", run.Attempt, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect timestamp artifact: %v", err)
	}

	prepared, err := BuildBatchEnvelope(result, run, collectedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("build timestamp artifact: %v", err)
	}

	return manifest, BatchArtifact{Envelope: prepared.Envelope, Detail: &prepared.Result}
}

func coverageAtTime(t *testing.T, manifest Manifest, artifact BatchArtifact, collectedAt time.Time) operation.Envelope {
	t.Helper()

	run := *artifact.Envelope.Run

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: []BatchArtifact{artifact}, Run: run})
	if err != nil {
		t.Fatalf("reconcile timestamp artifact: %v", err)
	}

	coverage, err := BuildCoverageEnvelope(reconciliation, run, collectedAt.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("build timestamp coverage: %v", err)
	}

	return coverage
}
