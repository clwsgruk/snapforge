package ledger

import (
	"bytes"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func publishScanFixture(t *testing.T, p *Publisher, event operation.Envelope, files map[string][]byte) (databranch.ResultReceipt, error) {
	t.Helper()

	payload, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	files["envelope.json"] = payload
	handoff := databranch.ResultHandoff{
		RunID: event.Run.ID, RunAttempt: event.Run.Attempt, Phase: databranch.PhaseScan, OperationID: event.OperationID,
		ArtifactID: event.Run.ID, PayloadDigest: operation.PayloadDigest(payload),
	}
	run := ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: event.Run.ID, Attempt: event.Run.Attempt}

	result, err := readDirectArchive(encodeTestArchive(t, files), handoff, run)
	if err != nil {
		t.Fatal(err)
	}

	head, err := p.API.currentHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return p.commitDirectResult(t.Context(), head, handoff, result)
}

func TestDirectScanRejectsGenericWorkerErrorWithoutCoverage(t *testing.T) {
	event, _ := directScanFixture(t, 42, 1, "snapcrafters/example", testPublishTime)
	event.ScanResult = nil
	event.Status, event.Outcome = operation.StatusFailed, operation.OutcomeWorkerError
	event.OperatorRetryAllowed = event.Outcome.Retryable()
	event.Reason = "worker failed"

	payload, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	handoff := databranch.ResultHandoff{
		RunID: 42, RunAttempt: 1, Phase: databranch.PhaseScan, OperationID: event.OperationID,
		ArtifactID: 7, PayloadDigest: operation.PayloadDigest(payload),
	}
	run := ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	archive := encodeTestArchive(t, map[string][]byte{"envelope.json": payload})

	if _, err := readDirectArchive(archive, handoff, run); !errors.Is(err, ErrArtifactBinding) {
		t.Fatalf("generic worker failure produced a scan receipt without coverage: %v", err)
	}
}

func TestScanArchiveCannotPublishFromBeforeGenesis(t *testing.T) {
	fake := newFakeGit()
	p := directTestPublisher(t, fake, nil)
	event, files := directScanFixture(t, 42, 2, "snapcrafters/example", testPublishTime.Add(time.Minute))
	run := ActionsRun{CreatedAt: testPublishTime.Add(-time.Minute), Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 2}
	handoff := databranch.ResultHandoff{
		RunID: run.ID, RunAttempt: run.Attempt, Phase: databranch.PhaseScan, OperationID: event.OperationID,
		ArtifactID: 7, PayloadDigest: operation.PayloadDigest(files["envelope.json"]),
	}

	result, err := readDirectArchive(encodeTestArchive(t, files), handoff, run)
	if err != nil {
		t.Fatal(err)
	}

	head, err := p.directHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := p.commitDirectResult(t.Context(), head, handoff, result); !errors.Is(err, ErrArtifactBinding) || fake.patchSuccess != 0 {
		t.Fatalf("pre-genesis producer published a scan archive: ref updates=%d error=%v", fake.patchSuccess, err)
	}
}

func TestScanPinsFirstAvailableInventoryAcrossAttempts(t *testing.T) {
	at := testPublishTime.Add(-time.Hour)
	complete, files := directScanFixture(t, 42, 2, "snapcrafters/example", at)
	unavailable, _ := directScanFixture(t, 42, 1, "snapcrafters/example", at.Add(-time.Minute))
	unavailable.Status, unavailable.Outcome = operation.StatusFailed, operation.OutcomeInventoryUnavailable
	unavailable.Reason = "original inventory unavailable"
	unavailable.OperatorRetryAllowed = unavailable.Outcome.Retryable()
	unavailable.ScanResult.Inventory = operation.ScanInventory{Source: complete.ScanResult.Inventory.Source}
	unavailable.ScanResult.ExpectedRepositories = []string{}
	unavailable.ScanResult.Repositories = []operation.ScanRepositoryRef{}
	publisher := directTestPublisher(t, newFakeGit(), nil)

	initial, err := publishScanFixture(t, &publisher, unavailable, map[string][]byte{})
	if err != nil {
		t.Fatal(err)
	}

	pin := databranch.ScanInventoryPath(42)
	if _, err := publisher.API.fileAtPath(t.Context(), pin, initial.CommitSHA); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("unavailable inventory has a pin: %v", err)
	}

	restored, err := publishScanFixture(t, &publisher, complete, files)
	if err != nil {
		t.Fatal(err)
	}

	previous, err := publisher.API.fileAtPath(t.Context(), pin, restored.CommitSHA)
	if err != nil {
		t.Fatal(err)
	}

	latest := Head{CommitSHA: restored.CommitSHA}

	for _, alter := range []func(*operation.ScanResult){
		func(s *operation.ScanResult) { s.Inventory.Digest = operation.PayloadDigest([]byte("changed")) },
		func(s *operation.ScanResult) { s.Inventory.Source += "/changed" },
		func(s *operation.ScanResult) { s.Inventory.FetchedAt = s.Inventory.FetchedAt.Add(time.Second) },
		func(s *operation.ScanResult) { s.ExpectedRepositories = []string{"snapcrafters/changed"} },
	} {
		scan := *complete.ScanResult
		alter(&scan)

		if _, err := publisher.API.checkDirectInventory(t.Context(), latest, 42, scan); !errors.Is(err, ErrEventConflict) {
			t.Fatalf("rebound inventory = %v", err)
		}
	}

	complete.Run.Attempt++
	complete.EventID = "evt-scan-42-3"

	final, err := publishScanFixture(t, &publisher, complete, files)
	if err != nil {
		t.Fatal(err)
	}

	retained, err := publisher.API.fileAtPath(t.Context(), pin, final.CommitSHA)
	if err != nil || !bytes.Equal(previous, retained) {
		t.Fatalf("original pin was lost on scan replay: %v", err)
	}
}

func TestScanGapsAndOlderAttemptsPreserveObservedFinding(t *testing.T) {
	at := testPublishTime.Add(-time.Hour)
	repo := "snapcrafters/example"
	complete, files := directScanFixture(t, 42, 1, repo, at)

	publisher := directTestPublisher(t, newFakeGit(), nil)
	if _, err := publishScanFixture(t, &publisher, complete, files); err != nil {
		t.Fatal(err)
	}

	incomplete, _ := directScanFixture(t, 43, 1, repo, at.Add(time.Minute))
	incomplete.Status, incomplete.Outcome = operation.StatusFailed, operation.OutcomeScanIncomplete
	incomplete.OperatorRetryAllowed = incomplete.Outcome.Retryable()
	incomplete.ScanResult.ExpectedRepositories = []string{repo, "snapcrafters/absent"}

	ref, payload, err := operation.EncodeScanRepository(operation.RepositoryScan{Repository: repo, Reason: "collection timed out"}, incomplete.OccurredAt)
	if err != nil {
		t.Fatal(err)
	}

	incomplete.ScanResult.Repositories = []operation.ScanRepositoryRef{ref}

	partial, err := publishScanFixture(t, &publisher, incomplete, map[string][]byte{ref.Path(): payload})
	if err != nil {
		t.Fatal(err)
	}

	// An older complete observation with no findings arrives after the partial
	// scan. The original observation and its finding must survive both.
	older, olderFiles := directScanFixture(t, 41, 1, repo, at.Add(-time.Minute))
	oldRef := older.ScanResult.Repositories[0]

	result, err := operation.DecodeScanRepository(olderFiles[oldRef.Path()], oldRef)
	if err != nil {
		t.Fatal(err)
	}

	result.Findings, result.Classifications = nil, nil

	oldRef, olderFiles[oldRef.Path()], err = operation.EncodeScanRepository(result, older.OccurredAt)
	if err != nil {
		t.Fatal(err)
	}

	older.ScanResult.Repositories = []operation.ScanRepositoryRef{oldRef}

	late, err := publishScanFixture(t, &publisher, older, olderFiles)
	if err != nil {
		t.Fatal(err)
	}

	for _, receipt := range []databranch.ResultReceipt{partial, late} {
		state, err := publisher.API.Load(t.Context(), Head{CommitSHA: receipt.CommitSHA}, nil)
		if err != nil {
			t.Fatal(err)
		}

		d := state.Dashboard
		if len(d.Findings) != 1 || d.Findings[0].Status != observation.FindingOpen || !d.Findings[0].LastSeenAt.Equal(at) ||
			d.LastScan.ID != incomplete.ScanResult.ID || d.LastScan.ReturnedRepositories != 1 || d.LastScan.CompleteRepositories != 0 ||
			len(d.LastScan.MissingRepositories) != 1 || d.LastScan.MissingRepositories[0] != "snapcrafters/absent" {
			t.Fatalf("scan gaps lost a finding or coverage: scan=%+v findings=%+v", d.LastScan, d.Findings)
		}
	}
}
