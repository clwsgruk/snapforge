package maintenance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestNumericObservationFindingWorkflowReplay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		runID int64
	}{
		{
			name:  "ordinary run",
			runID: 32958248855,
		},
		{
			name:  "run above binary float precision",
			runID: 9007199254740993,
		},
		{
			name:  "maximum signed run ID",
			runID: 9223372036854775807,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newReplayStore(t)
			engine := newTestEngine(t, execution.Config{
				DatabasePath:       store.Path(),
				ApplicationVersion: RuntimeVersion,
			})
			gateway := &policyGateway{}
			classifier := &unexpectedClassifier{}
			remediator := &policyRemediator{root: t.TempDir()}

			service, err := New(Config{
				WritesEnabled:    false,
				NotificationUser: "operator",
				AgentClassifier:  classifier,
				Remediators:      []remediation.Remediator{remediator},
			}, Dependencies{
				Engine:  engine,
				Store:   store,
				Gateway: gateway,
				Logger:  slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatalf("create numeric replay service: %v", err)
			}

			if err := engine.Launch(); err != nil {
				t.Fatalf("launch numeric replay engine: %v", err)
			}

			// Store historical JSON directly: fixture construction must not round
			// the number or introduce current producer provenance defaults.
			original := json.RawMessage(fmt.Sprintf(`{"material_fingerprint":"original","optional":null,"failed_runs":[{"id":%d,"run_attempt":2,"head_sha":"original","workflow_kind":"release","name":"Build","path":".github/workflows/release-to-candidate.yml","updated_at":"2026-09-18T00:00:00Z","details":{"evidence_complete":true,"job_evidence":[{"id":"9223372036854775807","name":"Build","conclusion":"failure","complete":true,"lines":["Download snap \"go\" (unexpected EOF)"],"annotations":[]}]}}]}`, tc.runID))

			reference, err := store.CreateDocument(t.Context(), "repository_observation", "numeric-original", original)
			if err != nil {
				t.Fatalf("store original numeric observation: %v", err)
			}

			var observation map[string]any
			if err := store.ReadDocument(t.Context(), reference, &observation); err != nil {
				t.Fatalf("read finding observation: %v", err)
			}

			findings := extractFindings("snapcrafters/example", reference, observation)
			if len(findings) != 1 {
				t.Fatalf("extracted findings = %d, want 1", len(findings))
			}

			input := findings[0]

			wantURL := fmt.Sprintf("https://github.com/snapcrafters/example/actions/runs/%d/attempts/2", tc.runID)
			if input.RunID != tc.runID || input.Finding.SourceURL != wantURL {
				t.Fatalf("finding run ID = %d, URL = %q; want %d, %q", input.RunID, input.Finding.SourceURL, tc.runID, wantURL)
			}

			if err := store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store numeric finding: %v", err)
			}

			handle, err := dbos.RunWorkflow(engine.Context(), service.findingWorkflow, input, dbos.WithWorkflowID("numeric-original"))
			if err != nil {
				t.Fatalf("start original finding workflow: %v", err)
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil || result.Outcome != "recovery-disabled" || result.Disposition != "transient" || result.FindingID != input.Finding.ID {
				t.Fatalf("original workflow result = %+v, error = %v; want transient recovery-disabled for %q", result, err, input.Finding.ID)
			}

			originalDetail, err := engine.Detail("numeric-original")
			if err != nil {
				t.Fatalf("read original journal: %v", err)
			}

			classificationStep := numericClassificationStep(t, originalDetail)
			assertNumericJournalSource(t, classificationStep.Output, tc.runID, reference)

			var checkpoint classificationAssessment

			checkpointRef, err := store.ClassificationCheckpoint(t.Context(), assessmentKey(input), &checkpoint)
			if err != nil {
				t.Fatalf("read typed classification checkpoint: %v", err)
			}

			if checkpoint.Source.RunID != tc.runID || checkpoint.Source.ObservationRef != reference || checkpoint.Source.ExecutionID != "numeric-original" || checkpoint.Source.RunAttempt != 2 || checkpoint.Source.HeadSHA != "original" {
				t.Errorf("checkpoint source = %+v; want exact original run tuple and observation", checkpoint.Source)
			}

			var checkpointBefore json.RawMessage
			if err := store.ReadDocument(t.Context(), checkpointRef, &checkpointBefore); err != nil {
				t.Fatalf("read original checkpoint bytes: %v", err)
			}

			fork, err := dbos.ForkWorkflow[findingResult](engine.Context(), dbos.ForkWorkflowInput{
				OriginalWorkflowID: "numeric-original",
				ForkedWorkflowID:   "numeric-replayed",
				StartStep:          uint(classificationStep.ID + 1),
			})
			if err != nil {
				t.Fatalf("fork completed finding after classification: %v", err)
			}

			replayed, err := fork.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil || replayed != result {
				t.Fatalf("replayed workflow result = %+v, error = %v; want %+v", replayed, err, result)
			}

			replayedDetail, err := engine.Detail("numeric-replayed")
			if err != nil {
				t.Fatalf("read replayed journal: %v", err)
			}

			replayedStep := numericClassificationStep(t, replayedDetail)
			if !bytes.Equal(replayedStep.Output, classificationStep.Output) {
				t.Errorf("copied classification output changed: original = %s, replayed = %s", classificationStep.Output, replayedStep.Output)
			}

			var checkpointAfter, observationAfter json.RawMessage
			if err := store.ReadDocument(t.Context(), checkpointRef, &checkpointAfter); err != nil {
				t.Fatalf("read checkpoint after replay: %v", err)
			}

			if err := store.ReadDocument(t.Context(), reference, &observationAfter); err != nil {
				t.Fatalf("read observation after replay: %v", err)
			}

			if !bytes.Equal(checkpointBefore, checkpointAfter) || !bytes.Equal(original, observationAfter) {
				t.Errorf("replay changed persisted bytes: checkpoint = %s, observation = %s", checkpointAfter, observationAfter)
			}

			if classifier.calls.Load() != 0 || remediator.calls.Load() != 0 || gateway.posts.Load() != 0 || gateway.checks.Load() != 0 {
				t.Errorf("observe replay effects: agent = %d, remediation = %d, mutation = %d, Pages checks = %d; want all zero", classifier.calls.Load(), remediator.calls.Load(), gateway.posts.Load(), gateway.checks.Load())
			}
		})
	}
}

func numericClassificationStep(t *testing.T, detail execution.Detail) execution.StepProjection {
	t.Helper()

	if detail.ApplicationVersion != RuntimeVersion {
		t.Errorf("journal runtime version = %q, want %q", detail.ApplicationVersion, RuntimeVersion)
	}

	if len(detail.Steps) != 2 || detail.Steps[0].Name != "classify-finding" || detail.Steps[1].Name != "check-automatic-rerun-budget" {
		t.Fatalf("finding journal steps = %+v; want classification followed by rerun budget check", detail.Steps)
	}

	return detail.Steps[0]
}

func assertNumericJournalSource(t *testing.T, output json.RawMessage, runID int64, reference string) {
	t.Helper()

	var journal struct {
		Source struct {
			RunID          json.RawMessage `json:"run_id"`
			ObservationRef string          `json:"observation_ref"`
			ExecutionID    string          `json:"execution_id"`
		} `json:"source"`
		Jobs []struct {
			Job struct {
				ID string `json:"id"`
			} `json:"job"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(output, &journal); err != nil {
		t.Fatalf("decode journal identity projection: %v", err)
	}

	if string(journal.Source.RunID) != strconv.FormatInt(runID, 10) || journal.Source.ObservationRef != reference || journal.Source.ExecutionID != "numeric-original" {
		t.Errorf("journal source = %+v; want exact numeric token and immutable original source", journal.Source)
	}

	if len(journal.Jobs) != 1 {
		t.Fatalf("journal jobs = %d, want 1", len(journal.Jobs))
	}

	if journal.Jobs[0].Job.ID != "9223372036854775807" {
		t.Errorf("journal job ID = %q, want %q", journal.Jobs[0].Job.ID, "9223372036854775807")
	}
}
