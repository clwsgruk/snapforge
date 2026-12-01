package repair

import (
	"encoding/json"
	"errors"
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
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source defect"},
		BaseSHA:        "0123456789abcdef0123456789abcdef01234567", FailedHeadSHA: "fedcba9876543210fedcba9876543210fedcba98",
	}
}

func TestRepairAdmissionRejectsDispatchedSourceOverride(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := workerRequestFixture()
		request.BaseSHA, request.FailedHeadSHA = "", ""

		sha := hegel.Draw(ht, hegel.FromRegex(`[a-f0-9]{40}`, true))
		switch hegel.Draw(ht, hegel.Integers[int](0, 2)) {
		case 0:
			request.BaseSHA = sha
		case 1:
			request.FailedHeadSHA = sha
		case 2:
			request.WorkflowPath = ".github/workflows/different.yml"
		}

		if err := AdmitWorker(t.Context(), request, "", "", "", time.Now()); !errors.Is(err, ErrInvalidReservation) {
			ht.Fatalf("dispatched source override was not refused before GitHub access: %v", err)
		}
	}, hegel.WithTestCases(20))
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
	directory := t.TempDir()

	statsPath := filepath.Join(directory, "stats.json")
	if err := os.WriteFile(statsPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write repair stats: %v", err)
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	result := LoopResult{
		Outcome: operation.OutcomeValidationExhausted, RepairIteration: operation.MaxRepairIterations,
		Reason: "github-workflow rejected candidate", StatsPath: statsPath,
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
