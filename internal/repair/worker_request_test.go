package repair

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/validation"
)

func workerRequestFixture() Request {
	return Request{
		SchemaVersion: RequestSchemaVersion, OperationID: "op-repair-test",
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source defect"},
		BaseSHA:        "0123456789abcdef0123456789abcdef01234567", FailedHeadSHA: "fedcba9876543210fedcba9876543210fedcba98",
	}
}

func TestRepairArtifactIdentityIncludesTheActionsAttempt(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,100}`, true))
		run := operation.Run{ID: hegel.Draw(ht, hegel.Integers[int64](1, 5_000_000_000)), Attempt: hegel.Draw(ht, hegel.Integers[int](1, 100))}
		first := repairEvidenceName("repair-candidate", id, run)

		run.Attempt++
		if repairEvidenceName("repair-candidate", id, run) == first {
			ht.Fatal("distinct Actions attempts would publish the same artifact name")
		}
	}, hegel.WithTestCases(20))
}

func TestRepairRequestRejectsUnknownFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := workerRequestFixture()

		data, err := json.Marshal(request)
		if err != nil {
			ht.Fatalf("marshal request: %v", err)
		}

		var object map[string]any
		if err := json.Unmarshal(data, &object); err != nil {
			ht.Fatalf("prepare request object: %v", err)
		}

		object["unexpected_"+hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,12}`, true))] = hegel.Draw(ht, hegel.Text().MaxSize(40))

		mutated, err := json.Marshal(object)
		if err != nil {
			ht.Fatalf("marshal mutated request: %v", err)
		}

		if _, err := decodeRequest(mutated); err == nil {
			ht.Fatal("repair request accepted an unknown field")
		}
	}, hegel.WithTestCases(40))
}

func TestThirdRejectionEnvelopeHasNoStagingCandidate(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	result := LoopResult{
		Outcome: operation.OutcomeValidationExhausted, RepairIteration: operation.MaxRepairIterations,
		Reason: "github-workflow rejected candidate",
	}

	for iteration := range operation.MaxRepairIterations {
		result.Attempts = append(result.Attempts, Attempt{
			Iteration: iteration + 1, Status: "rejected", StartedAt: now.Add(-time.Minute), CompletedAt: now.Add(-time.Minute),
			Agent:       operation.RepairAgentStats{Model: "openrouter/example", InputTokens: 32, RunnerSeconds: 1},
			PatchDigest: "sha256:" + strings.Repeat("a", 64),
			Validators:  []validation.ValidatorStats{{ValidatorID: "github-workflow", Status: "failed"}},
		})
	}

	envelope, err := newRepairEnvelope(workerRequestFixture(), result, now)
	if err != nil {
		t.Fatalf("build exhausted envelope: %v", err)
	}

	if envelope.EligibleForStaging() || envelope.Status != operation.StatusFailed || !envelope.OperatorRetryAllowed ||
		len(envelope.RepairAttempts) != operation.MaxRepairIterations || envelope.RepairAttempts[0].Outcome != operation.RepairAttemptRejected {
		t.Fatalf("exhausted repair became stageable or was not visibly retryable: %#v", envelope)
	}

	for _, evidence := range envelope.Evidence {
		if evidence.Kind == "repair-candidate" {
			t.Fatal("exhausted repair contains candidate evidence")
		}
	}
}

func failedForRequest(e operation.Envelope, r Request) bool {
	return e.Validate() == nil && e.Status == operation.StatusFailed && e.Outcome == operation.OutcomeWorkerError &&
		e.OperationID == r.OperationID && e.Run != nil && *e.Run == r.Run && e.Subject == r.subject() && e.Kind == operation.KindRepair &&
		e.RequestID == r.RequestID && e.Lineage == r.Lineage && e.RepairIteration == r.RepairIteration &&
		e.Staging == nil && len(e.Evidence) == 0 && len(e.RepairAttempts) == 0 && len(e.PublicEvidence) == 0
}

func TestNormalizeRepairRejectsMalformedAndMisboundResults(t *testing.T) {
	now := time.Unix(1738300000, 0).UTC()

	hegel.Test(t, func(ht *hegel.T) {
		request := workerRequestFixture()
		request.Run.Attempt = hegel.Draw(ht, hegel.Integers(1, 1000))
		request.OperationID = "op-" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,80}`, true))

		e, err := newRepairEnvelope(request, LoopResult{Outcome: operation.OutcomeNoPatch, RepairIteration: 1}, now)
		if err != nil {
			ht.Fatal(err)
		}

		data, err := json.Marshal(e)
		if err != nil {
			ht.Fatal(err)
		}

		if got := normalizeRepairEnvelope(data, request, "", operation.StepSuccess, now); got.Outcome != operation.OutcomeNoPatch {
			ht.Fatalf("valid result: %+v", got)
		}

		switch hegel.Draw(ht, hegel.SampledFrom([]string{"bad JSON", "attempt", "run", "operation", "finding", "repository", "iteration"})) {
		case "bad JSON":
			data = append(append(data, '!'), hegel.Draw(ht, hegel.Binary(0, 2000))...)
		case "attempt":
			request.Run.Attempt++
		case "run":
			request.Run.ID++
		case "operation":
			request.OperationID += "-other"
		case "finding":
			request.Finding.ID += "-other"
		case "repository":
			request.Finding.Repository += "-other"
		case "iteration":
			request.RepairIteration++
		}

		if got := normalizeRepairEnvelope(data, request, "", operation.StepSuccess, now); !failedForRequest(got, request) {
			ht.Fatalf("worker result escaped request binding: %+v", got)
		}
	}, hegel.WithTestCases(1000))
}

func TestNormalizeRepairRequiresMatchingValidatedEvidence(t *testing.T) {
	f := buildStagedRepairFixture(t)

	archive := filepath.Join(t.TempDir(), "candidate.zip")
	if err := os.WriteFile(archive, f.archive, 0o600); err != nil {
		t.Fatal(err)
	}

	staged, err := stagePublishedRepair(t.Context(), &stagingRecorder{}, f.record, f.audit, f.durableCandidate, stageOptions{attempt: 3, root: t.TempDir(), canWrite: true, now: f.now, authorize: f.authorize})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"validated", "legacy", "missing archive", "different archive", "different producer", "different patch", "different usage", "worker staging"} {
		t.Run(name, func(t *testing.T) {
			e := f.validation
			e.Evidence = []operation.EvidenceRef{e.Evidence[0]}
			e.Evidence[0].Name = repairEvidenceName(candidateEvidenceKind, e.OperationID, *e.Run)

			final := operation.RepairAttemptSummary{
				Iteration: 1, Outcome: operation.RepairAttemptOutcome(operation.OutcomeValidated), StartedAt: e.OccurredAt, CompletedAt: e.OccurredAt,
				Agent: f.bundle.Manifest.Agent, PatchDigest: f.bundle.Manifest.PatchDigest,
			}
			for _, v := range f.bundle.Manifest.Validators {
				final.Validators = append(final.Validators, operation.RepairValidatorSummary{Name: v.ValidatorID, Status: "passed"})
			}

			e.RepairAttempts = []operation.RepairAttemptSummary{final}
			path := archive

			switch name {
			case "legacy":
				e.RepairAttempts = nil
			case "missing archive":
				path += "-missing"
			case "different archive":
				e.Evidence[0].Digest = operation.PayloadDigest(nil)
			case "different producer":
				e.Evidence[0].Name += "-other"
			case "different patch":
				e.RepairAttempts[0].PatchDigest = operation.PayloadDigest(nil)
			case "different usage":
				e.RepairAttempts[0].Agent.InputTokens++
			case "worker staging":
				e = staged
			}

			request := workerRequestFixture()
			request.OperationID, request.Run, request.Finding.ID = e.OperationID, *e.Run, e.Subject.FindingID
			request.Classification.FindingID = e.Subject.FindingID

			raw, err := operation.Encode(e)
			if err != nil {
				t.Fatal(err)
			}

			got := normalizeRepairEnvelope(raw, request, path, operation.StepSuccess, f.now)
			if name == "legacy" || name == "validated" {
				if got.Outcome != operation.OutcomeValidated || len(got.RepairAttempts) != len(e.RepairAttempts) {
					t.Fatalf("valid candidate: %+v", got)
				}
			} else if !failedForRequest(got, request) {
				t.Fatalf("invalid candidate: %+v", got)
			}
		})
	}
}
