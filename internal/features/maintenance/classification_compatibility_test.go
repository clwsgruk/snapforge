package maintenance

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestHistoricalClassificationAssessment(t *testing.T) {
	// This is the unversioned shape journaled by classify-finding before v14.
	const payload = `{
  "classification": {
    "id": "old-id",
    "classifier_id": "github-pages",
    "disposition": "transient",
    "confidence": 0.95,
    "authoritative": true
  },
  "signal": {
    "ClassifierID": "github-pages",
    "Matched": true,
    "Disposition": "transient",
    "Confidence": 0.95,
    "Authoritative": true,
    "Recovery": "pages-state",
    "Validation": [
      "desktop-entry"
    ],
    "Evidence": [
      "Deployment failed, try again later."
    ]
  },
  "jobs": [
    {
      "job": {
        "id": "1",
        "complete": true,
        "conclusion": "failure",
        "lines": [
          "Deployment failed, try again later."
        ]
      },
      "selected": {
        "ClassifierID": "github-pages",
        "Matched": true,
        "Disposition": "transient",
        "Confidence": 0.95,
        "Authoritative": true,
        "Recovery": "pages-state"
      },
      "signals": [
        {
          "ClassifierID": "github-pages",
          "Matched": true,
          "Disposition": "transient",
          "Confidence": 0.95,
          "Authoritative": true,
          "Recovery": "pages-state"
        }
      ]
    }
  ],
  "workflow_path": "dynamic/pages/pages-build-deployment"
}`

	var assessment classificationAssessment

	unmarshalErr := json.Unmarshal([]byte(payload), &assessment)
	if unmarshalErr != nil {
		t.Fatalf("decode historical classification step: %v", unmarshalErr)
	}

	if assessment.PolicyRevision != "" {
		t.Errorf("legacy assessment acquired policy revision %q", assessment.PolicyRevision)
	}

	if assessment.Classification.ID != "old-id" {
		t.Errorf("classification ID = %q, want old-id", assessment.Classification.ID)
	}

	if !assessment.Signal.Authoritative {
		t.Error("legacy decision lost its authority")
	}

	if !assessment.Signal.Requires(triage.RecoveryPagesState) {
		t.Error("legacy decision lost its Pages recovery requirement")
	}

	if !assessment.Signal.KnownRecovery() {
		t.Errorf("legacy recovery policy is no longer recognized: %+v", assessment.Signal)
	}

	if !slices.Equal(assessment.Signal.Validation, []string{"desktop-entry"}) {
		t.Errorf("legacy validators = %v, want [desktop-entry]", assessment.Signal.Validation)
	}

	if len(assessment.Jobs) != 1 {
		t.Fatalf("legacy job count = %d, want 1", len(assessment.Jobs))
	}

	if len(assessment.Jobs[0].Matches) != 1 {
		t.Fatalf("legacy match count = %d, want 1", len(assessment.Jobs[0].Matches))
	}

	encoded, err := json.Marshal(assessment)
	if err != nil {
		t.Fatalf("encode compatible assessment: %v", err)
	}

	if !strings.Contains(string(encoded), `"Recovery":"pages-state"`) {
		t.Fatalf("changed recovery wire shape: %s", encoded)
	}
}

func TestFindingIdentityBindsPolicyWithoutChangingAttempt(t *testing.T) {
	input := findingInput{
		Finding: harness.Finding{
			ID:         "example",
			Repository: "snapcrafters/example",
		},
		ObservationRef: "observation",
		RunAttempt:     2,
	}

	current := findingExecutionID(input, true, triage.PolicyRevision)

	previousPolicy := findingExecutionID(input, true, "triage-v13")
	if current == previousPolicy {
		t.Errorf("policy revision omitted from workflow identity: %s", current)
	}

	observeMode := findingExecutionID(input, false, triage.PolicyRevision)
	if current == observeMode {
		t.Errorf("write/observe mode omitted from workflow identity: %s", current)
	}

	repeated := findingExecutionID(input, true, triage.PolicyRevision)
	if current != repeated {
		t.Fatal("same revision changed workflow identity")
	}

	input.RunAttempt++

	nextAttempt := findingExecutionID(input, true, triage.PolicyRevision)
	if current == nextAttempt {
		t.Fatal("new attempt reused workflow identity")
	}
}

func TestClassificationIdentityIsStable(t *testing.T) {
	input := findingInput{
		Finding: harness.Finding{
			ID:         "example",
			Repository: "snapcrafters/example",
		},
		ObservationRef: "observation",
		RunAttempt:     2,
	}
	decision := triage.Signal{
		ClassifierID:  "snapcraft-service",
		Disposition:   harness.Transient,
		Authoritative: true,
	}

	first := classificationRecord(input, decision)

	second := classificationRecord(input, decision)
	if first.ID != second.ID {
		t.Fatalf("same policy classification changed identity: %q %q", first.ID, second.ID)
	}
}

// storeLegacyObservation removes only the metadata absent before evidence v1.
// The original collected document remains immutable.
func storeLegacyObservation(t *testing.T, store *state.Store, input findingInput) findingInput {
	t.Helper()

	observation := map[string]any{}

	readDocumentErr := store.ReadDocument(t.Context(), input.ObservationRef, &observation)
	if readDocumentErr != nil {
		t.Fatalf("read observation for legacy replay: %v", readDocumentErr)
	}

	for _, run := range objectList(observation["failed_runs"]) {
		details, ok := run["details"].(map[string]any)
		if !ok {
			t.Fatal("collected run has no evidence details")
		}

		for _, job := range objectList(details["job_evidence"]) {
			delete(job, "line_sources")
			delete(job, "evidence_version")
			delete(job, "omitted_diagnostics")
		}
	}

	reference, err := store.CreateDocument(t.Context(), "observation", "legacy", observation)
	if err != nil {
		t.Fatalf("store legacy observation: %v", err)
	}

	input.ObservationRef = reference
	input.Finding.ObservationRef = reference

	return input
}
