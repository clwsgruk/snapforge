package ledger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

var testPublishTime = time.Unix(1_700_010_000, 0).UTC()

func testOptions() Options {
	return Options{ApplicationVersion: "test", Now: func() time.Time { return testPublishTime }}
}

func testBase() State {
	return NewState(Head{CommitSHA: "base", TreeSHA: "tree"}, EmptyDashboard("test", testPublishTime.Add(-time.Hour)))
}

func TestReturnedScanBatchFinishesItsPhase(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, _ := testScanEvents(42, "snapcrafters/first", testPublishTime.Add(-time.Hour), nil)
		want := snapshot.PhaseSuccess

		if !hegel.Draw(ht, hegel.Booleans()) {
			batch.ScanBatch.Repositories[0] = operation.RepositoryScan{
				Repository: "snapcrafters/first", Reason: "worker-error",
			}
			want = snapshot.PhaseFailure
		}

		state, _ := applyChange(ht, testBase(), batch)
		projected := state.Operations[batch.OperationID].Operation

		if projected.Status != operation.StatusRunning || len(projected.Phases) != 1 {
			ht.Fatalf("batch must leave one phase on a running scan: %+v", projected)
		}

		got := projected.Phases[0]
		if got.Status != want || !got.CompletedAt.Equal(batch.OccurredAt) {
			ht.Fatalf("returned batch phase = %+v, want %s at %s", got, want, batch.OccurredAt)
		}
	})
}

func testScanEvents(runID int64, repository string, collectedAt time.Time, findings []observation.Finding) (operation.Envelope, operation.Envelope) {
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: runID, Attempt: 1}
	operationID := fmt.Sprintf("op-scan-%d", runID)
	result := operation.RepositoryScan{
		Repository: repository, Complete: true, Findings: findings,
		Observation: &observation.Observation{
			SchemaVersion: 3, CollectedAt: collectedAt.UTC().Format(time.RFC3339), RepositorySource: "inventory",
			Repositories: []string{repository},
			FailedRuns:   []observation.WorkflowRun{{Repository: repository, ID: runID + 1000, Name: fmt.Sprintf("scan-%d", runID), Role: "build"}},
		},
	}
	batch := operation.ScanBatchResult{
		ScanID: operation.ScanIDForRun(runID), InventoryDigest: "sha256:" + strings.Repeat("a", 64),
		RunAttempt: 1, BatchID: "batch-1", ExpectedRepositories: []string{repository},
		Repositories: []operation.RepositoryScan{result},
	}

	resultDigest, err := batch.Digest()
	if err != nil {
		panic(err)
	}

	batchEvent := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-batch-%d-1", runID), OperationID: operationID,
		Kind: operation.KindScan, Run: &run, Status: operation.StatusRunning,
		OccurredAt: collectedAt.Add(time.Minute), ScanBatch: &batch,
	}
	coverageRun := run
	coverage := operation.Scan{
		ID:                   operation.ScanIDForRun(runID),
		Inventory:            operation.ScanInventory{Source: "inventory", Digest: batch.InventoryDigest, FetchedAt: collectedAt.Add(-time.Minute)},
		ExpectedRepositories: []string{repository},
		Batches: []operation.ScanBatch{{
			ID: batch.BatchID, RunAttempt: batch.RunAttempt, ResultDigest: resultDigest,
			ExpectedRepositories: []string{repository}, ReturnedRepositories: []string{repository}, CompleteRepositories: []string{repository},
		}},
	}
	coverageEvent := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-coverage-%d-1", runID), OperationID: operationID,
		Kind: operation.KindScan, Run: &coverageRun, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
		OccurredAt: collectedAt.Add(2 * time.Minute), Scan: &coverage,
	}

	return batchEvent, coverageEvent
}

func applyChange(ht *hegel.T, base State, events ...operation.Envelope) (State, Change) {
	change, err := Apply(base, events, testOptions())
	if err != nil {
		ht.Fatalf("Apply(): %v", err)
	}

	return advanceState(ht, base, change), change
}

func advanceState(ht *hegel.T, base State, change Change) State {
	state := NewState(base.Head, change.Dashboard)
	state.Operations = maps.Clone(base.Operations)
	state.Scans = maps.Clone(base.Scans)
	state.ScanBatches = maps.Clone(base.ScanBatches)

	state.Events = maps.Clone(base.Events)
	if state.Operations == nil {
		state.Operations = make(map[string]OperationRecord)
	}

	if state.Scans == nil {
		state.Scans = make(map[string]ScanRecord)
	}

	if state.ScanBatches == nil {
		state.ScanBatches = make(map[string]ScanBatchRecord)
	}

	if state.Events == nil {
		state.Events = make(map[string]AuditRecord)
	}

	for _, record := range change.Records {
		switch {
		case strings.HasPrefix(record.Path, "operations/"):
			decoded, err := DecodeOperationRecord(record.Content)
			if err != nil {
				ht.Fatalf("decode %s: %v", record.Path, err)
			}

			state.Operations[decoded.Operation.ID] = decoded
		case strings.HasPrefix(record.Path, "audit/"):
			decoded, err := DecodeAuditRecord(record.Content)
			if err != nil {
				ht.Fatalf("decode %s: %v", record.Path, err)
			}

			if decoded.Accepted {
				state.Events[decoded.EventID] = decoded
			}
		case strings.HasSuffix(record.Path, "/batches/index.json"):
			if _, err := DecodeScanBatchIndex(record.Content); err != nil {
				ht.Fatalf("decode %s: %v", record.Path, err)
			}
		case strings.Contains(record.Path, "/batches/"):
			decoded, err := DecodeScanBatchRecord(record.Content)
			if err != nil {
				ht.Fatalf("decode %s: %v", record.Path, err)
			}

			state.ScanBatches[scanBatchKey(decoded.ScanID, decoded.BatchID)] = decoded
		case strings.HasPrefix(record.Path, "scans/"):
			decoded, err := DecodeScanRecord(record.Content)
			if err != nil {
				ht.Fatalf("decode %s: %v", record.Path, err)
			}

			state.Scans[decoded.ScanID] = decoded
		}
	}

	return state
}

func TestStagedCoverageOrderingAndReplay(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 1_000_000))
		repository := fmt.Sprintf("snapcrafters/repository-%d", runID)
		oldTime := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_800_000_000)), 0).UTC()
		newTime := oldTime.Add(time.Duration(hegel.Draw(ht, hegel.Integers(1, 3600))) * time.Second)
		base := testBase()
		base.Dashboard.Observations.Repositories = []string{repository}
		base.Dashboard.Observations.FailedRuns = []observation.WorkflowRun{{Repository: repository, ID: 99, Name: "old", Role: "build"}}
		base.Dashboard.Coverage = []snapshot.RepositoryCoverage{{Repository: repository, CollectedAt: oldTime, ScanID: "scan-old"}}
		base.Dashboard.Findings = []observation.Finding{{
			ID: "finding-old", Repository: repository, Kind: "failed-run", Status: observation.FindingOpen,
			Summary: "old failure", ObservationRef: "scan-old", FirstSeenAt: oldTime, LastSeenAt: oldTime,
		}}

		batch, coverage := testScanEvents(runID, repository, newTime, nil)

		forward, _ := applyChange(ht, base, batch)
		if got := forward.Dashboard.Observations.FailedRuns[0].Name; got != "old" {
			ht.Fatalf("staged batch changed observation to %q", got)
		}

		if forward.Dashboard.Findings[0].Status != observation.FindingOpen {
			ht.Fatal("staged batch resolved a finding without coverage")
		}

		forward, _ = applyChange(ht, forward, coverage)

		reverse, coverageChange := applyChange(ht, base, coverage)
		if reverse.Dashboard.LastScan == nil || reverse.Dashboard.LastScan.Status != snapshot.ScanIncomplete ||
			!strings.Contains(reverse.Dashboard.LastScan.Reason, "awaiting batch") {
			ht.Fatalf("coverage without its staged batch is not awaiting: state=%+v change=%+v", reverse.Dashboard.LastScan, coverageChange.Dashboard.LastScan)
		}

		reverse, _ = applyChange(ht, reverse, batch)

		forwardJSON, err := forward.Dashboard.Encode()
		if err != nil {
			ht.Fatalf("encode forward dashboard: %v", err)
		}

		reverseJSON, err := reverse.Dashboard.Encode()
		if err != nil {
			ht.Fatalf("encode reverse dashboard: %v", err)
		}

		if !bytes.Equal(forwardJSON, reverseJSON) {
			ht.Fatalf("publication order changed dashboard:\nforward %s\nreverse %s", forwardJSON, reverseJSON)
		}

		if forward.Dashboard.Findings[0].Status != observation.FindingResolved {
			ht.Fatal("exact coverage reference did not resolve the absent finding")
		}

		replayed, err := Apply(forward, []operation.Envelope{batch, coverage}, testOptions())
		if err != nil {
			ht.Fatalf("replay Apply(): %v", err)
		}

		if !replayed.Empty() || len(replayed.Acknowledged) != 2 {
			ht.Fatalf("replay created an effect: %+v", replayed)
		}

		conflicting := coverage

		conflicting.Reason = "different payload"

		quarantined, err := Apply(forward, []operation.Envelope{conflicting}, testOptions())
		if err != nil {
			ht.Fatalf("conflicting replay was not quarantined: %v", err)
		}

		if len(quarantined.Dashboard.Quarantined) != 1 {
			ht.Fatalf("conflicting replay did not produce one quarantine entry: %+v", quarantined.Dashboard.Quarantined)
		}

		for _, entry := range forward.Dashboard.Audit {
			receipt, ok := forward.Events[entry.EventID]
			if !ok {
				ht.Fatalf("visible audit %s has no receipt at the same head", entry.EventID)
			}

			wantJSON, _ := json.Marshal(receipt.Entry)

			gotJSON, _ := json.Marshal(entry)
			if !bytes.Equal(gotJSON, wantJSON) {
				ht.Fatalf("audit projection mismatch for %s", entry.EventID)
			}
		}
	})
}

func TestObservationTimestampOrdering(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 900_000))
		repository := "snapcrafters/repository"
		firstTime := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_800_000_000)), 0).UTC()
		delta := hegel.Draw(ht, hegel.Integers(-60, 60))
		secondTime := firstTime.Add(time.Duration(delta) * time.Second)
		finding := observation.Finding{ID: "finding-first", Repository: repository, Summary: "first", Status: observation.FindingOpen}

		firstBatch, firstCoverage := testScanEvents(runID, repository, firstTime, []observation.Finding{finding})
		secondBatch, secondCoverage := testScanEvents(runID+1, repository, secondTime, nil)
		state, _ := applyChange(ht, testBase(), firstBatch, firstCoverage)
		state, _ = applyChange(ht, state, secondBatch, secondCoverage)

		coverage := state.Dashboard.Coverage[0]
		if delta > 0 {
			if coverage.ScanID != operation.ScanIDForRun(runID+1) || state.Dashboard.Findings[0].Status != observation.FindingResolved {
				ht.Fatalf("newer observation did not win: coverage %+v finding %+v", coverage, state.Dashboard.Findings[0])
			}
		} else if coverage.ScanID != operation.ScanIDForRun(runID) || state.Dashboard.Findings[0].Status != observation.FindingOpen {
			ht.Fatalf("older/equal observation replaced existing state: delta %d coverage %+v finding %+v", delta, coverage, state.Dashboard.Findings[0])
		}
	})
}

func syncCoverageOutcome(event *operation.Envelope) {
	if event.Scan.CoverageComplete() {
		event.Status = operation.StatusSucceeded
		event.Outcome = operation.OutcomeCompleted
		event.OperatorRetryAllowed = false
	} else {
		event.Status = operation.StatusFailed
		event.Outcome = operation.OutcomeScanIncomplete
		event.OperatorRetryAllowed = true
	}
}

func TestCoverageBindingMutationsAreRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, coverage := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
		state, _ := applyChange(ht, testBase(), batch)
		mutation := hegel.Draw(ht, hegel.Integers(0, 5))

		switch mutation {
		case 0:
			coverage.Scan.ExpectedRepositories = append(coverage.Scan.ExpectedRepositories, "snapcrafters/other")
			coverage.Scan.Batches[0].ExpectedRepositories = append(coverage.Scan.Batches[0].ExpectedRepositories, "snapcrafters/other")
		case 1:
			coverage.Scan.Batches[0].CompleteRepositories = nil
		case 2:
			coverage.Scan.Batches[0].ResultDigest = "sha256:" + strings.Repeat("b", 64)
		case 3:
			coverage.Run.Repository = "other/controller"
		case 4:
			coverage.OperationID = "op-other"
		case 5:
			coverage.Scan.Inventory.Digest = "sha256:" + strings.Repeat("b", 64)
		}

		syncCoverageOutcome(&coverage)

		if err := coverage.Validate(); err != nil {
			ht.Fatalf("mutation %d made the envelope independently invalid: %v", mutation, err)
		}

		change, err := Apply(state, []operation.Envelope{coverage}, testOptions())
		if err != nil {
			ht.Fatalf("Apply() rejected the whole publication after binding mutation %d: %v", mutation, err)
		}

		if len(change.Dashboard.Quarantined) != 1 {
			ht.Fatalf("binding mutation %d did not quarantine exactly one event: %+v", mutation, change.Dashboard.Quarantined)
		}
	})
}

func TestFindingRepositoryCollisionIsRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		base := testBase()
		base.Dashboard.Findings = []observation.Finding{{ID: "finding-shared", Repository: "snapcrafters/first", Status: observation.FindingOpen}}
		finding := observation.Finding{ID: "finding-shared", Repository: "snapcrafters/second", Summary: "collision", Status: observation.FindingOpen}
		batch, coverage := testScanEvents(42, "snapcrafters/second", time.Unix(1_700_000_000, 0).UTC(), []observation.Finding{finding})

		change, err := Apply(base, []operation.Envelope{batch, coverage}, testOptions())
		if err != nil {
			ht.Fatalf("finding collision stopped publication: %v", err)
		}

		if len(change.Dashboard.Quarantined) != 1 || change.Dashboard.Quarantined[0].Reason == "" {
			ht.Fatalf("finding collision was not quarantined with a reason: %+v", change.Dashboard.Quarantined)
		}
	})
}

func TestBatchesApplyIndependentlyAndExpire(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		collectedAt := time.Unix(1_700_000_000, 0).UTC()
		first, coverage := testScanEvents(42, "snapcrafters/first", collectedAt, nil)
		second, secondCoverage := testScanEvents(42, "snapcrafters/second", collectedAt, nil)
		second.EventID = "evt-batch-42-1-second"
		second.ScanBatch.BatchID = "batch-2"
		secondReference := secondCoverage.Scan.Batches[0]
		secondReference.ID = "batch-2"

		secondDigest, err := second.ScanBatch.Digest()
		if err != nil {
			ht.Fatalf("digest second batch: %v", err)
		}

		secondReference.ResultDigest = secondDigest

		coverage.Scan.ExpectedRepositories = append(coverage.Scan.ExpectedRepositories, "snapcrafters/second")
		coverage.Scan.Batches = append(coverage.Scan.Batches, secondReference)

		state, _ := applyChange(ht, testBase(), first, coverage)
		if len(state.Dashboard.Observations.FailedRuns) != 1 || state.Dashboard.Observations.FailedRuns[0].Repository != "snapcrafters/first" {
			ht.Fatalf("present batch did not apply independently: %+v", state.Dashboard.Observations.FailedRuns)
		}

		if !strings.Contains(state.Dashboard.LastScan.Reason, "awaiting batch: batch-2") {
			ht.Fatalf("missing second batch has no awaiting indicator: %+v", state.Dashboard.LastScan)
		}

		expiredOptions := testOptions()
		expiredOptions.Now = func() time.Time { return coverage.OccurredAt.Add(BatchRetention) }

		expired, err := Apply(testBase(), []operation.Envelope{coverage}, expiredOptions)
		if err != nil {
			ht.Fatalf("Apply() at retention deadline: %v", err)
		}

		if !strings.Contains(expired.Dashboard.LastScan.Reason, "within 60 days") || !slices.Contains(expired.Dashboard.LastScan.MissingRepositories, "snapcrafters/second") {
			ht.Fatalf("expired batch was not treated as not returned: %+v", expired.Dashboard.LastScan)
		}
	})
}

func TestClassificationRepositoryCollisionIsRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		base := testBase()
		base.Dashboard.Classifications = []observation.Classification{{
			ID: "classification-shared", FindingID: "finding-first", Repository: "snapcrafters/first", Summary: "first",
		}}
		finding := observation.Finding{ID: "finding-second", Repository: "snapcrafters/second", Summary: "second", Status: observation.FindingOpen}
		classification := observation.Classification{
			ID: "classification-shared", FindingID: finding.ID, Repository: "snapcrafters/second", Summary: "collision", Confidence: 0.5,
		}
		batch, coverage := testScanEvents(42, "snapcrafters/second", time.Unix(1_700_000_000, 0).UTC(), []observation.Finding{finding})
		batch.ScanBatch.Repositories[0].Classifications = []observation.Classification{classification}

		digest, err := batch.ScanBatch.Digest()
		if err != nil {
			ht.Fatalf("digest batch: %v", err)
		}

		coverage.Scan.Batches[0].ResultDigest = digest

		change, err := Apply(base, []operation.Envelope{batch, coverage}, testOptions())
		if err != nil {
			ht.Fatalf("classification collision stopped publication: %v", err)
		}

		if len(change.Dashboard.Quarantined) != 1 || change.Dashboard.Quarantined[0].Reason == "" {
			ht.Fatalf("classification collision was not quarantined with a reason: %+v", change.Dashboard.Quarantined)
		}
	})
}

func TestForgeryCannotHideValidEventInEitherOrder(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, valid := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
		forged := valid
		forged.Reason = "forged conflicting event"

		forgedFirst := hegel.Draw(ht, hegel.Booleans())
		if forgedFirst {
			forged.OccurredAt = valid.OccurredAt.Add(-time.Second)
		} else {
			forged.OccurredAt = valid.OccurredAt.Add(time.Second)
		}

		change, err := Apply(testBase(), []operation.Envelope{batch, valid, forged}, testOptions())
		if err != nil {
			ht.Fatalf("Apply(): %v", err)
		}

		if len(change.Dashboard.Quarantined) != 1 || change.Dashboard.LastScan == nil || change.Dashboard.LastScan.Status != snapshot.ScanComplete {
			ht.Fatalf("valid event was hidden in forgedFirst=%t: %+v", forgedFirst, change.Dashboard)
		}
	})
}

func TestAuditActorUsesServerVerifiedEventField(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
		batch.Actor = "jnsgruk"

		state, _ := applyChange(ht, testBase(), batch)
		if got := state.Events[batch.EventID].Entry.Actor; got != "jnsgruk" {
			ht.Fatalf("audit actor = %q, want server-verified jnsgruk", got)
		}
	})
}

func TestGenericFailureCannotReplaceTerminalEvent(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1}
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

		state, _ := applyChange(ht, testBase(), success, failure)
		if state.Dashboard.Operations[0].Status != operation.StatusSucceeded || state.Dashboard.Operations[0].Outcome != operation.OutcomeValidated {
			ht.Fatalf("late failure replaced terminal event: %+v", state.Dashboard.Operations[0])
		}

		if receipt := state.Events[failure.EventID]; !receipt.Accepted || receipt.Entry.Action != "terminal-event-protected" {
			ht.Fatal("late generic failure was not recorded as a protected, deduplicated no-op")
		}
	})
}
