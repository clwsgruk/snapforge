package scan

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// DefaultInventorySource is the public URL for the default Tokenator inventory.
const DefaultInventorySource = "https://github.com/" + DefaultTokenatorRepository + "/blob/HEAD/" + DefaultTokenatorPath

// CoverageJob binds reconciliation inputs and output paths to an Actions run.
type CoverageJob struct {
	ScanID          string
	InventorySource string
	Run             operation.Run
	RequestID       string
	Manifest        string
	Failure         string
	Results         string
	EnvelopeOutput  string
	CoverageOutput  string
	GitHubOutput    string
}

// Reconcile writes the terminal scan envelope and coverage report.
func (j CoverageJob) Reconcile(now func() time.Time) error {
	manifest := readReconcileManifest(j.Manifest)
	failure := readReconcileFailure(j.Failure)

	results, err := LoadBatchArtifacts(j.Results)
	if err != nil {
		results = nil // Lost or unreadable results become missing coverage, never success.
	}

	reconciliation, err := Reconcile(ReconcileRequest{
		ScanID: j.ScanID, InventorySource: j.InventorySource, Manifest: manifest, Failure: failure,
		Artifacts: results, Run: j.Run, RequestID: j.RequestID,
	})

	occurredAt := now()

	var envelope operation.Envelope
	if err == nil {
		envelope, err = BuildCoverageEnvelope(reconciliation, j.Run, occurredAt)
	}

	if err != nil {
		reconciliation, envelope = j.failure(occurredAt, err)
	}

	envelope.RequestID = j.RequestID

	return j.writeOutputs(reconciliation.Coverage, envelope)
}

func (j CoverageJob) failure(occurredAt time.Time, err error) (Reconciliation, operation.Envelope) {
	reconciliation := Reconciliation{
		Coverage: Coverage{
			ScanID:               j.ScanID,
			Inventory:            InventorySource{URL: j.InventorySource},
			ExpectedRepositories: []string{},
			Batches:              []CoverageBatch{},
		},
	}
	envelope := operation.FailureRecord(operation.Expected{
		OperationID: "op-" + j.ScanID,
		Kind:        operation.KindScan,
		Run:         j.Run,
		StepOutcome: operation.StepFailure,
		OccurredAt:  occurredAt,
	}, err)

	return reconciliation, envelope
}

func (j CoverageJob) writeOutputs(coverage Coverage, envelope operation.Envelope) error {
	envelopeData, err := operation.Encode(envelope)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(j.EnvelopeOutput, envelopeData); err != nil {
		return err
	}

	data, err := json.MarshalIndent(coverage, "", "  ")
	if err != nil {
		return fmt.Errorf("encode scan coverage: %w", err)
	}

	if err := workerprocess.WriteFile(j.CoverageOutput, append(data, '\n')); err != nil {
		return err
	}

	// The summary is best effort. Publication depends on the envelope and outputs.
	_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Scan coverage\n\nOutcome: %s\n\nExpected repositories: %d\n",
		envelope.Outcome, len(coverage.ExpectedRepositories)))

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"event-id": envelope.EventID, "run-attempt": strconv.Itoa(j.Run.Attempt),
	})
}

func readReconcileManifest(path string) *Manifest {
	data, err := workerprocess.ReadOptionalFile(path, MaxManifestBytes)
	if err != nil || len(data) == 0 {
		return nil
	}

	manifest, err := DecodeManifest(data)
	if err != nil {
		return nil
	}

	return &manifest
}

func readReconcileFailure(path string) *DiscoveryFailure {
	data, err := workerprocess.ReadOptionalFile(path, MaxDiscoveryFailureBytes)
	if err != nil || len(data) == 0 {
		return nil
	}

	failure, err := DecodeDiscoveryFailure(data)
	if err != nil {
		return nil
	}

	return &failure
}
