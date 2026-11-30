package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
	"hegel.dev/go/hegel"
)

func drawDiagnosticText(ht *hegel.T) string {
	return Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(120)))
}

func drawRepositoryResult(ht *hegel.T, name string, index int) RepositoryScan {
	result := RepositoryScan{Repository: name, Complete: hegel.Draw(ht, hegel.Booleans())}
	if !result.Complete {
		result.Reason = Diagnostic("incomplete: " + drawDiagnosticText(ht))

		return result
	}

	collectedAt := drawInstant(ht)
	result.Observation = &observation.Observation{
		SchemaVersion: 3, CollectedAt: collectedAt.UTC().Format(time.RFC3339),
		RepositorySource: "snapcrafters/tokenator:tokenator.yaml", Repositories: []string{name},
		Workflows: []observation.Workflow{{
			Repository: name, Name: drawDiagnosticText(ht), Path: ".github/workflows/ci.yml", State: "active",
			URL: "https://github.com/" + name + "/actions/workflows/ci.yml",
		}},
		WorkflowFilenameDrift: []observation.Workflow{{
			Repository: name, Name: drawDiagnosticText(ht), Path: "ci.yml", ExpectedPath: ".github/workflows/ci.yml", State: "active",
			URL: "https://github.com/" + name + "/actions/workflows/ci.yml",
		}},
		FailedRuns: []observation.WorkflowRun{{
			Repository: name, ID: int64(index + 1), Name: drawDiagnosticText(ht), Role: "update", Attempt: 1,
			URL: "https://github.com/" + name + "/actions/runs/1",
		}},
		InProgressRuns: []observation.WorkflowRun{{
			Repository: name, ID: int64(index + 101), Name: drawDiagnosticText(ht), Role: "update", Attempt: 1,
			URL: "https://github.com/" + name + "/actions/runs/2",
		}},
		PullRequests: []observation.PullRequest{{
			Repository: name, Number: index + 1, Title: drawDiagnosticText(ht), URL: "https://github.com/" + name + "/pull/1",
		}},
		TestingIssues: []observation.Issue{{
			Repository: name, Number: index + 1, Title: drawDiagnosticText(ht), URL: "https://github.com/" + name + "/issues/1",
		}},
		ConfigErrors: []observation.ConfigError{{
			Source: "tokenator.yaml", Scope: name, Message: drawDiagnosticText(ht),
			URL: "https://raw.githubusercontent.com/snapcrafters/tokenator/main/tokenator.yaml",
		}},
	}

	finding := harness.Finding{
		ID: fmt.Sprintf("finding-%d", index), Repository: name, Kind: "failed-run", Fingerprint: "failed-run:update:test",
		Status: harness.FindingOpen, Summary: drawDiagnosticText(ht), SourceURL: "https://github.com/" + name + "/actions/runs/1",
		ObservationRef: fmt.Sprintf("observation-%d", index), FirstSeenAt: collectedAt, LastSeenAt: collectedAt,
	}
	result.Findings = []harness.Finding{finding}

	evidence := make([]string, 0, MaxClassificationEvidence)
	for range hegel.Draw(ht, hegel.Integers(0, MaxClassificationEvidence)) {
		evidence = append(evidence, drawDiagnosticText(ht))
	}

	result.Classifications = []harness.Classification{{
		ID: fmt.Sprintf("classification-%d", index), FindingID: finding.ID, Repository: name, Revision: 1,
		ClassifierID: "test", Disposition: harness.Unknown,
		Confidence: float64(hegel.Draw(ht, hegel.Integers(0, 100))) / 100,
		Summary:    drawDiagnosticText(ht), Evidence: evidence, CreatedAt: collectedAt,
	}}

	return result
}

// drawBatch draws several repositories, including complete and incomplete
// results, with nested content in every observation collection.
func drawBatch(ht *hegel.T) ScanBatchResult {
	batch := ScanBatchResult{
		ScanID: hegel.Draw(ht, identifiers), InventoryDigest: hegel.Draw(ht, digests),
		RunAttempt: hegel.Draw(ht, hegel.Integers(1, 5)), BatchID: hegel.Draw(ht, identifiers),
	}

	for index := range hegel.Draw(ht, hegel.Integers(2, 10)) {
		name := fmt.Sprintf("snapcrafters/repository-%d", index)
		batch.ExpectedRepositories = append(batch.ExpectedRepositories, name)
		batch.Repositories = append(batch.Repositories, drawRepositoryResult(ht, name, index))
	}

	return batch
}

// drawCoverage always includes a fully missing batch and a partially returned
// batch, and draws additional batches with arbitrary complete subsets.
func drawCoverage(ht *hegel.T) Scan {
	scan := drawScanSummary(ht)

	for batchIndex := range hegel.Draw(ht, hegel.Integers(2, 7)) {
		batch := ScanBatch{ID: fmt.Sprintf("batch-%d", batchIndex), RunAttempt: 1, ResultDigest: hegel.Draw(ht, digests)}

		for repositoryIndex := range hegel.Draw(ht, hegel.Integers(1, 6)) {
			name := fmt.Sprintf("snapcrafters/repository-%d-%d", batchIndex, repositoryIndex)
			scan.ExpectedRepositories = append(scan.ExpectedRepositories, name)
			batch.ExpectedRepositories = append(batch.ExpectedRepositories, name)

			returned := batchIndex > 0 && (batchIndex > 1 || repositoryIndex > 0)
			if batchIndex > 1 {
				returned = hegel.Draw(ht, hegel.Booleans())
			}

			if !returned {
				continue
			}

			batch.ReturnedRepositories = append(batch.ReturnedRepositories, name)
			if batchIndex > 1 || repositoryIndex%2 == 0 {
				batch.CompleteRepositories = append(batch.CompleteRepositories, name)
			}
		}

		if len(batch.ReturnedRepositories) == 0 {
			batch.RunAttempt = 0
			batch.ResultDigest = ""
		}

		scan.Batches = append(scan.Batches, batch)
	}

	if hegel.Draw(ht, hegel.Booleans()) {
		for index := range scan.Batches {
			scan.Batches[index].RunAttempt = 1
			scan.Batches[index].ResultDigest = hegel.Draw(ht, digests)
			scan.Batches[index].ReturnedRepositories = slices.Clone(scan.Batches[index].ExpectedRepositories)
			scan.Batches[index].CompleteRepositories = slices.Clone(scan.Batches[index].ExpectedRepositories)
		}
	}

	return scan
}

func scanEnvelope(scan *Scan) Envelope {
	run := Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: 42, Attempt: 1}

	if scan != nil {
		coverage := *scan
		coverage.ID = ScanIDForRun(run.ID)
		scan = &coverage
	}

	envelope := Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-scan-42", OperationID: "op-scan-42", Kind: KindScan,
		Run: &run, Status: StatusSucceeded, Outcome: OutcomeCompleted,
		OccurredAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), Scan: scan,
	}
	if scan != nil && !scan.CoverageComplete() {
		envelope.Status = StatusFailed
		envelope.Outcome = OutcomeScanIncomplete
		envelope.OperatorRetryAllowed = true
	}

	return envelope
}

func batchEnvelope(batch *ScanBatchResult) Envelope {
	attempt := 1

	if batch != nil {
		staged := *batch
		staged.ScanID = ScanIDForRun(42)
		batch = &staged
		attempt = batch.RunAttempt
	}

	run := Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: 42, Attempt: attempt}

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-batch-42", OperationID: "op-batch-42", Kind: KindScan,
		Run: &run, Status: StatusRunning,
		OccurredAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), ScanBatch: batch,
	}
}

func measureEnvelope(measure *Measure) Envelope {
	run := Run{Repository: "clwsgruk/snapforge", Workflow: "measure.yml", ID: 43, Attempt: 1}

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-measure-43", OperationID: "op-measure-43", Kind: KindMeasure,
		Run: &run, Status: StatusSucceeded, Outcome: OutcomeCompleted,
		OccurredAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), Measure: measure,
	}
}

func TestScanSectionsRoundTrip(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		scan := drawCoverage(ht)
		if err := scan.Validate(); err != nil {
			ht.Fatalf("generated coverage is invalid: %v", err)
		}

		assertEnvelopeRoundTrip(ht, scanEnvelope(&scan))
	})
}

func TestScanBatchSectionsRoundTrip(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch := drawBatch(ht)
		if err := batch.Validate(); err != nil {
			ht.Fatalf("generated batch is invalid: %v", err)
		}

		assertEnvelopeRoundTrip(ht, batchEnvelope(&batch))
	})
}

func assertEnvelopeRoundTrip(ht *hegel.T, envelope Envelope) {
	data, err := json.Marshal(envelope)
	if err != nil {
		ht.Fatalf("marshal envelope: %v", err)
	}

	decoded, err := Decode(data)
	if err != nil {
		ht.Fatalf("Decode() rejected a valid section: %v", err)
	}

	again, err := json.Marshal(decoded)
	if err != nil {
		ht.Fatalf("marshal decoded section: %v", err)
	}

	if !bytes.Equal(again, data) {
		ht.Fatalf("round trip changed the encoding:\n got %s\nwant %s", again, data)
	}
}

func TestCoverageContractViolationsAreRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		scan := drawCoverage(ht)
		mutation := hegel.Draw(ht, hegel.Integers(0, 9))
		ht.Note(fmt.Sprintf("coverage mutation %d", mutation))

		switch mutation {
		case 0:
			index := hegel.Draw(ht, hegel.Integers(0, len(scan.Batches)-1))
			scan.Batches[index].ID = scan.Batches[(index+1)%len(scan.Batches)].ID
		case 1:
			index := hegel.Draw(ht, hegel.Integers(0, len(scan.ExpectedRepositories)-1))
			name := scan.ExpectedRepositories[index]

			for batchIndex := range scan.Batches {
				scan.Batches[batchIndex].ExpectedRepositories = slices.DeleteFunc(scan.Batches[batchIndex].ExpectedRepositories, func(value string) bool { return value == name })
				scan.Batches[batchIndex].ReturnedRepositories = slices.DeleteFunc(scan.Batches[batchIndex].ReturnedRepositories, func(value string) bool { return value == name })
				scan.Batches[batchIndex].CompleteRepositories = slices.DeleteFunc(scan.Batches[batchIndex].CompleteRepositories, func(value string) bool { return value == name })
			}
		case 2:
			index := hegel.Draw(ht, hegel.Integers(0, len(scan.Batches)-1))
			scan.Batches[index].ReturnedRepositories = append(scan.Batches[index].ReturnedRepositories, "outside/inventory")
		case 3:
			batch := &scan.Batches[hegel.Draw(ht, hegel.Integers(0, len(scan.Batches)-1))]
			name := batch.ExpectedRepositories[hegel.Draw(ht, hegel.Integers(0, len(batch.ExpectedRepositories)-1))]
			batch.ReturnedRepositories = slices.DeleteFunc(batch.ReturnedRepositories, func(value string) bool { return value == name })
			batch.CompleteRepositories = append(batch.CompleteRepositories, name)
		case 4:
			secret, _ := drawSecret(ht)
			scan.Inventory.Source += " " + secret
		case 5:
			scan.Inventory.Digest = drawToken(ht)
		case 6:
			index := hegel.Draw(ht, hegel.Integers(0, len(scan.ExpectedRepositories)-1))
			scan.ExpectedRepositories = append(scan.ExpectedRepositories, scan.ExpectedRepositories[index])
		case 7:
			scan.Inventory.Source = "https://example.com/tokenator.yaml"
		case 8:
			index := hegel.Draw(ht, hegel.Integers(0, len(scan.Batches)-1))
			scan.Batches[index].ResultDigest = drawToken(ht)
		case 9:
			scan.Batches[0].ReturnedRepositories = nil
			scan.Batches[0].CompleteRepositories = nil
			scan.Batches[0].RunAttempt = 1
			scan.Batches[0].ResultDigest = hegel.Draw(ht, digests)
		}

		if err := scan.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v after coverage mutation %d, want ErrInvalid", err, mutation)
		}
	})
}

func ensureCompleteResult(ht *hegel.T, result *RepositoryScan, index int) {
	name := result.Repository
	result.Complete = true
	result.Reason = ""

	if result.Observation == nil {
		result.Observation = &observation.Observation{
			SchemaVersion: 3, CollectedAt: drawInstant(ht).Format(time.RFC3339),
			RepositorySource: "inventory", Repositories: []string{name},
			Workflows: []observation.Workflow{{Repository: name}}, WorkflowFilenameDrift: []observation.Workflow{{Repository: name}},
			FailedRuns: []observation.WorkflowRun{{Repository: name}}, InProgressRuns: []observation.WorkflowRun{{Repository: name}},
			PullRequests: []observation.PullRequest{{Repository: name}}, TestingIssues: []observation.Issue{{Repository: name}},
			ConfigErrors: []observation.ConfigError{{Scope: name}},
		}
	}

	if len(result.Findings) == 0 {
		result.Findings = []harness.Finding{{ID: fmt.Sprintf("finding-extra-%d", index), Repository: name}}
	}

	if len(result.Classifications) == 0 {
		result.Classifications = []harness.Classification{{
			ID: fmt.Sprintf("classification-extra-%d", index), FindingID: result.Findings[0].ID,
			Repository: name, Confidence: 0.5, Evidence: []string{"evidence"},
		}}
	}

	if len(result.Classifications[0].Evidence) == 0 {
		result.Classifications[0].Evidence = []string{"evidence"}
	}
}

func TestBatchContractViolationsAreRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch := drawBatch(ht)
		mutation := hegel.Draw(ht, hegel.Integers(0, 24))
		index := hegel.Draw(ht, hegel.Integers(0, len(batch.Repositories)-1))
		result := &batch.Repositories[index]
		ht.Note(fmt.Sprintf("batch mutation %d at repository %d", mutation, index))

		switch mutation {
		case 0:
			ensureCompleteResult(ht, result, index)
			result.Observation = nil
		case 1:
			result.Complete = false
			result.Reason = ""
			result.Observation = nil
			result.Findings = nil
			result.Classifications = nil
		case 2:
			ensureCompleteResult(ht, result, index)
			result.Observation.CollectedAt = "2026-11-30T12:00:00.123Z"
		case 3:
			ensureCompleteResult(ht, result, index)
			result.Observation.Repositories = []string{"wrong/repository"}
		case 4:
			ensureCompleteResult(ht, result, index)
			observation := result.Observation

			switch hegel.Draw(ht, hegel.Integers(0, 6)) {
			case 0:
				observation.Workflows[0].Repository = "wrong/repository"
			case 1:
				observation.WorkflowFilenameDrift[0].Repository = "wrong/repository"
			case 2:
				observation.FailedRuns[0].Repository = "wrong/repository"
			case 3:
				observation.InProgressRuns[0].Repository = "wrong/repository"
			case 4:
				observation.PullRequests[0].Repository = "wrong/repository"
			case 5:
				observation.TestingIssues[0].Repository = "wrong/repository"
			case 6:
				observation.ConfigErrors[0].Scope = ""
			}
		case 5:
			ensureCompleteResult(ht, result, index)
			result.Findings[0].ID = hegel.Draw(ht, hegel.SampledFrom([]string{"/unsafe", ".leading", "contains/slash"}))
		case 6:
			other := (index + 1) % len(batch.Repositories)
			ensureCompleteResult(ht, result, index)
			ensureCompleteResult(ht, &batch.Repositories[other], other)
			batch.Repositories[other].Findings[0].ID = result.Findings[0].ID
		case 7:
			other := (index + 1) % len(batch.Repositories)
			ensureCompleteResult(ht, result, index)
			ensureCompleteResult(ht, &batch.Repositories[other], other)
			batch.Repositories[other].Classifications[0].ID = result.Classifications[0].ID
		case 8:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].FindingID = "missing-finding"
		case 9:
			ensureCompleteResult(ht, result, index)
			secret, _ := drawSecret(ht)
			result.Observation.Workflows[0].Name += " " + secret
		case 10:
			ensureCompleteResult(ht, result, index)
			secret, _ := drawSecret(ht)
			result.Findings[0].Summary += " " + secret
		case 11:
			ensureCompleteResult(ht, result, index)
			secret, _ := drawSecret(ht)
			result.Classifications[0].Summary += " " + secret
		case 12:
			ensureCompleteResult(ht, result, index)
			secret, _ := drawSecret(ht)
			result.Classifications[0].Evidence[0] += " " + secret
		case 13:
			batch.Repositories = slices.Delete(batch.Repositories, index, index+1)
		case 14:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].Evidence = make([]string, MaxClassificationEvidence+1)
		case 15:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].Evidence[0] = strings.Repeat("x", MaxClassificationEvidenceRunes+1)
		case 16:
			ensureCompleteResult(ht, result, index)
			result.Findings[0].SourceURL = "https://example.com/result"
		case 17:
			batch.Repositories = append(batch.Repositories, *result)
		case 18:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].Confidence = hegel.Draw(ht, hegel.SampledFrom([]float64{math.NaN(), math.Inf(1), -0.01, 1.01}))
		case 19:
			batch.BatchID = "/unsafe"
		case 20:
			result.Complete = false
			result.Observation = nil
			result.Findings = nil
			result.Classifications = nil
			result.Reason = strings.Repeat("x", MaxRepositoryReasonRunes+1)
		case 21:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].ID = "../unsafe"
		case 22:
			ensureCompleteResult(ht, result, index)
			result.Findings[0].Summary = strings.Repeat("x", MaxRecordSummaryRunes+1)
		case 23:
			ensureCompleteResult(ht, result, index)
			result.Classifications[0].Summary = strings.Repeat("x", MaxRecordSummaryRunes+1)
		case 24:
			ensureCompleteResult(ht, result, index)

			result.Observation.Workflows = make([]observation.Workflow, 13)
			for workflowIndex := range result.Observation.Workflows {
				result.Observation.Workflows[workflowIndex] = observation.Workflow{Repository: result.Repository, Name: strings.Repeat("x", MaxDiagnosticRunes)}
			}
		}

		if err := batch.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v after batch mutation %d, want ErrInvalid", err, mutation)
		}
	})
}

func TestEnvelopeRequiresAndScopesTypedSections(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		scan := drawScanSummary(ht)
		batch := drawBatchSummary(ht, 1, false)
		measure := drawMeasure(ht)
		validScan := scanEnvelope(&scan)
		validBatch := batchEnvelope(&batch)
		validMeasure := measureEnvelope(&measure)
		recordedBy := Run{Repository: "clwsgruk/snapforge", Workflow: "sweep.yml", ID: 99, Attempt: 1}

		var envelope Envelope

		switch hegel.Draw(ht, hegel.Integers(0, 11)) {
		case 0:
			envelope = validScan
			envelope.Scan = nil
		case 1:
			envelope = validMeasure
			envelope.Measure = nil
		case 2:
			envelope = validMeasure
			envelope.Scan = &scan
		case 3:
			envelope = validScan
			envelope.Measure = &measure
		case 4:
			envelope = validBatch
			envelope.Scan = &scan
		case 5:
			envelope = validBatch
			envelope.Run.Attempt++
		case 6:
			envelope = validMeasure
			envelope.ScanBatch = &batch
		case 7:
			envelope = validBatch
			envelope.Status = StatusSucceeded
			envelope.Outcome = OutcomeCompleted
		case 8:
			envelope = validScan
			envelope.Run.ID++
		case 9:
			envelope = validScan
			envelope.RecordedBy = &recordedBy
		case 10:
			envelope = validBatch
			envelope.Run.Workflow = "repair.yml"
		case 11:
			envelope = validBatch
			envelope.RecordedBy = &recordedBy
		}

		if err := envelope.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v for wrongly scoped or absent typed section, want ErrInvalid", err)
		}
	})
}

func directCoverageComplete(scan Scan) bool {
	returned := make(map[string]bool)
	complete := make(map[string]bool)

	for _, batch := range scan.Batches {
		for _, name := range batch.ReturnedRepositories {
			returned[name] = true
		}

		for _, name := range batch.CompleteRepositories {
			complete[name] = true
		}
	}

	for _, name := range scan.ExpectedRepositories {
		if !returned[name] || !complete[name] {
			return false
		}
	}

	return true
}

func TestCoverageOutcomeMatchesCompleteness(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		scan := drawCoverage(ht)

		wantComplete := directCoverageComplete(scan)
		if got := scan.CoverageComplete(); got != wantComplete {
			ht.Fatalf("CoverageComplete() = %t, direct set computation = %t", got, wantComplete)
		}

		if len(scan.ExpectedRepositories) == 0 {
			ht.Fatal("coverage generator produced an empty inventory")
		}

		envelope := scanEnvelope(&scan)
		if err := envelope.Validate(); err != nil {
			ht.Fatalf("matching outcome rejected: %v", err)
		}

		if envelope.Outcome == OutcomeCompleted {
			envelope.Outcome = OutcomeScanIncomplete
			envelope.Status = StatusFailed
		} else {
			envelope.Outcome = OutcomeCompleted
			envelope.Status = StatusSucceeded
		}

		envelope.OperatorRetryAllowed = false

		if err := envelope.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("mismatched coverage outcome was accepted: %v", err)
		}
	})
}

func TestRedactionWalkFailsClosedOnMaps(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		value := map[string]string{drawDiagnosticText(ht): drawDiagnosticText(ht)}

		var p problems

		validateDiagnosticStrings(&p, "scan.unhandled", reflect.ValueOf(value))

		if p.err() == nil {
			ht.Fatal("map input did not fail closed")
		}
	})
}

func TestMeasureValidationAndRoundTrip(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		measure := drawMeasure(ht)
		assertEnvelopeRoundTrip(ht, measureEnvelope(&measure))

		negative := -1 - hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64-1))
		switch hegel.Draw(ht, hegel.Integers(0, 6)) {
		case 0:
			measure.TreeBytes = negative
		case 1:
			measure.DashboardBytes = negative
		case 2:
			measure.ReachableHistoryBytes = negative
		case 3:
			measure.WeeklyGrowthBytes = negative
		case 4:
			measure.FileCount = negative
		case 5:
			measure.CommitCount = negative
		case 6:
			measure.SnapshotFetchMilliseconds = negative
		}

		if err := measure.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v for negative measurement, want ErrInvalid", err)
		}
	})
}

// TestBatchCapIsDefenceInDepthAfterRepositoryCaps overflows both budgets;
// independently valid producers normally trip the 24 KiB per-repository cap first.
func TestBatchCapIsDefenceInDepthAfterRepositoryCaps(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch := drawBatchSummary(ht, 1, false)
		batch.ExpectedRepositories = nil
		batch.Repositories = nil
		filler := strings.Repeat("x", MaxRecordSummaryRunes)

		for repositoryIndex := range MaxScanBatchRepositories {
			name := fmt.Sprintf("snapcrafters/repository-%d", repositoryIndex)

			result := RepositoryScan{
				Repository: name, Complete: true,
				Observation: &observation.Observation{SchemaVersion: 3, CollectedAt: drawInstant(ht).Format(time.RFC3339), RepositorySource: "inventory", Repositories: []string{name}},
			}
			for findingIndex := range MaxRepositoryFindings {
				result.Findings = append(result.Findings, harness.Finding{
					ID: fmt.Sprintf("finding-%d-%d", repositoryIndex, findingIndex), Repository: name, Summary: filler,
				})
			}

			batch.ExpectedRepositories = append(batch.ExpectedRepositories, name)
			batch.Repositories = append(batch.Repositories, result)
		}

		encoded, err := json.Marshal(batch)
		if err != nil {
			ht.Fatalf("marshal oversized batch: %v", err)
		}

		if len(encoded) <= MaxScanBatchBytes {
			ht.Fatalf("fixture has %d bytes, does not exercise %d-byte cap", len(encoded), MaxScanBatchBytes)
		}

		if err := batch.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v for batch over %d bytes, want ErrInvalid", err, MaxScanBatchBytes)
		}
	}, hegel.WithTestCases(5))
}

func TestRepositoryEncodedSizeCap(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch := drawBatchSummary(ht, 1, false)
		result := &batch.Repositories[0]

		result.Observation.Workflows = make([]observation.Workflow, 13)
		for index := range result.Observation.Workflows {
			result.Observation.Workflows[index] = observation.Workflow{Repository: result.Repository, Name: strings.Repeat("x", MaxDiagnosticRunes)}
		}

		encoded, err := json.Marshal(*result)
		if err != nil {
			ht.Fatalf("marshal oversized repository: %v", err)
		}

		if len(encoded) <= MaxRepositoryScanBytes {
			ht.Fatalf("repository fixture has %d bytes, does not exercise cap", len(encoded))
		}

		if err := batch.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate() = %v for oversized repository, want ErrInvalid", err)
		}
	}, hegel.WithTestCases(5))
}

func TestScanBatchDigestBindsCanonicalContent(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch := drawBatch(ht)

		first, err := batch.Digest()
		if err != nil {
			ht.Fatalf("Digest(): %v", err)
		}

		second, err := batch.Digest()
		if err != nil {
			ht.Fatalf("second Digest(): %v", err)
		}

		if first != second || !digest.MatchString(first) {
			ht.Fatalf("Digest() = %q then %q, want a stable SHA-256 digest", first, second)
		}

		encoded, err := json.Marshal(batch)
		if err != nil {
			ht.Fatalf("marshal batch: %v", err)
		}

		var decoded ScanBatchResult
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			ht.Fatalf("unmarshal batch: %v", err)
		}

		if err := decoded.Validate(); err != nil {
			ht.Fatalf("round-tripped batch is invalid: %v", err)
		}

		roundTripDigest, err := decoded.Digest()
		if err != nil {
			ht.Fatalf("Digest() after round trip: %v", err)
		}

		if roundTripDigest != first {
			ht.Fatalf("digest changed across JSON round trip: %q then %q", first, roundTripDigest)
		}

		batch.BatchID += "-changed"

		changed, err := batch.Digest()
		if err != nil {
			ht.Fatalf("Digest() after mutation: %v", err)
		}

		if changed == first {
			ht.Fatal("digest did not change with batch content")
		}
	})
}
