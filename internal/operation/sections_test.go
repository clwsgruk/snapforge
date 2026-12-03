package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"hegel.dev/go/hegel"
)

func drawDiagnosticText(ht *hegel.T) string {
	return Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(120)))
}

func drawRepositoryResult(ht *hegel.T, name string, index int, collectedAt time.Time) RepositoryScan {
	result := RepositoryScan{Repository: name, Complete: hegel.Draw(ht, hegel.Booleans())}
	if !result.Complete {
		result.Reason = Diagnostic("incomplete: " + drawDiagnosticText(ht))

		return result
	}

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

	finding := observation.Finding{
		ID: fmt.Sprintf("finding-%d", index), Repository: name, Kind: "failed-run", Fingerprint: "failed-run:update:test",
		Status: observation.FindingOpen, Summary: drawDiagnosticText(ht), SourceURL: "https://github.com/" + name + "/actions/runs/1",
		ObservationRef: fmt.Sprintf("scan:%d", index), FirstSeenAt: collectedAt, LastSeenAt: collectedAt,
	}
	result.Findings = []observation.Finding{finding}

	evidence := make([]string, 0, MaxClassificationEvidence)
	for range hegel.Draw(ht, hegel.Integers(0, MaxClassificationEvidence)) {
		evidence = append(evidence, drawDiagnosticText(ht))
	}

	result.Classifications = []observation.Classification{{
		ID: fmt.Sprintf("classification-%d", index), FindingID: finding.ID, Repository: name, Revision: 1,
		ClassifierID: "test", Disposition: observation.Unknown,
		Confidence: float64(hegel.Draw(ht, hegel.Integers(0, 100))) / 100,
		Summary:    drawDiagnosticText(ht), Evidence: evidence, CreatedAt: collectedAt,
	}}

	return result
}

func measureEnvelope(measure *Measure) Envelope {
	run := Run{Repository: "clwsgruk/snapforge", Workflow: MaintenanceWorkflow, ID: 43, Attempt: 1}

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-measure-43", OperationID: "op-measure-43", Kind: KindMeasure,
		Run: &run, Status: StatusSucceeded, Outcome: OutcomeCompleted,
		OccurredAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), Measure: measure,
	}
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

func TestRepositoryMemberBindsContentAndCoverage(t *testing.T) {
	t.Parallel()
	hegel.Test(t, func(ht *hegel.T) {
		when := drawInstant(ht)
		result := drawRepositoryResult(ht, "snapcrafters/example", 0, when)

		ref, data, err := EncodeScanRepository(result, when)
		if err != nil {
			ht.Fatal(err)
		}

		got, err := DecodeScanRepository(data, ref)
		if err != nil || got.Repository != result.Repository || got.Complete != result.Complete {
			ht.Fatalf("repository round trip: %v, %v", got, err)
		}

		for _, mutate := range []func(*ScanRepositoryRef){
			func(r *ScanRepositoryRef) { r.Repository = "snapcrafters/other" },
			func(r *ScanRepositoryRef) { r.Digest += "0" },
			func(r *ScanRepositoryRef) { r.Complete = !r.Complete },
			func(r *ScanRepositoryRef) { r.Reason += "x" },
		} {
			changed := ref
			mutate(&changed)

			if _, err := DecodeScanRepository(data, changed); err == nil {
				ht.Fatalf("accepted mismatched reference: %+v", changed)
			}
		}
	})
}
