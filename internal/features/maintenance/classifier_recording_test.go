package maintenance

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestClassifierRecordingPreservesEvidenceAndIdentity(t *testing.T) {
	assessment := classificationAssessment{
		PolicyRevision: "triage-v14",
		Classification: harness.Classification{CreatedAt: time.Date(2026, 9, 18, 1, 0, 0, 0, time.UTC)},
		Source: assessmentSource{
			Repository:  "snapcrafters/example",
			RunID:       123,
			RunAttempt:  2,
			HeadSHA:     "original",
			CompletedAt: "2026-09-18T00:05:00Z",
			Complete:    true,
		},
		Jobs: []triage.JobResult{{
			Job: triage.JobEvidence{
				ID:              "456",
				CompletedAt:     "2026-09-18T00:04:00Z",
				Complete:        true,
				EvidenceVersion: 1,
				Lines:           []string{"Authorization: Bearer private-token", "timeout"},
				LineSources:     []triage.LineSource{{Line: 8, Segment: 1}, {Line: 9, Segment: 1}},
			},
			Matches: []triage.Match{{
				ClassifierID: "test-rule",
				Matched:      true,
				Evidence:     []string{"timeout"},
				EvidenceReferences: []triage.EvidenceReference{{
					Kind: "log", Line: 9, Segment: 1,
				}},
			}},
		}},
	}

	evaluations, err := assessmentEvaluations(assessment, "db://documents/1", "live")
	if err != nil || len(evaluations) != 1 {
		t.Fatalf("adapt assessment: %+v, %v", evaluations, err)
	}

	first := evaluations[0]
	if first.Attempt.TimeSource != "job-completed-at" || first.Attempt.RunAttempt != 2 || !first.Complete {
		t.Fatalf("lost job coordinates or completeness: %+v", first)
	}

	if !first.Redacted || strings.Contains(string(first.Input), "private-token") {
		t.Fatalf("input was not redacted: %s", first.Input)
	}

	if len(first.Matches) != 1 {
		t.Fatalf("match count = %d, want 1", len(first.Matches))
	}

	if first.Matches[0].Role != "unavailable" || !strings.Contains(string(first.Matches[0].References), `"Line":9`) {
		t.Fatalf("invented old role or lost evidence position: %+v", first.Matches)
	}

	assessment.Source.Complete = false

	changed, err := assessmentEvaluations(assessment, "db://documents/2", "live")
	if err != nil {
		t.Fatalf("adapt changed assessment: %v", err)
	}

	if len(changed) != 1 {
		t.Fatalf("changed evaluation count = %d, want 1", len(changed))
	}

	if changed[0].ID == first.ID || changed[0].Complete {
		t.Fatalf("run completeness was omitted from evaluation identity: %+v, %v", changed, err)
	}
}

func TestClassificationCheckpointAvoidsRepeatedAgentCalls(t *testing.T) {
	for _, fixture := range loadClassificationReplays(t) {
		if fixture.Expected.AgentCalls == 0 || fixture.Expected.Error != "" {
			continue
		}

		store := newReplayStore(t)
		input := collectReplayObservation(t, store, fixture.collectionInput())

		upsertFindingErr := store.UpsertFinding(t.Context(), input.Finding)
		if upsertFindingErr != nil {
			t.Fatalf("store replay finding: %v", upsertFindingErr)
		}

		agent := &replayClassifier{outputs: fixture.Agent}

		service := &Service{store: store, triage: triage.New(triage.Registry(), agent)}
		for range 2 {
			_, classifyFindingErr := service.classifyFinding(t.Context(), input)
			if classifyFindingErr != nil {
				t.Fatalf("classify replay: %v", classifyFindingErr)
			}
		}

		if agent.calls != fixture.Expected.AgentCalls {
			t.Fatalf("checkpoint retried agent: calls=%d, want=%d", agent.calls, fixture.Expected.AgentCalls)
		}

		return
	}

	t.Fatal("no successful agent fixture available")
}

func TestMigrationPreservesOriginalObservationAndRetiredID(t *testing.T) {
	store := newReplayStore(t)
	input := collectReplayObservation(t, store, replayCollection{
		Jobs: []replayJob{{ID: "123", Name: "Build", Conclusion: "failure", Log: "service temporarily unavailable"}},
	})
	signal := triage.Signal{ClassifierID: "github-pages", Disposition: harness.Transient}

	assessment := classificationAssessment{
		Classification: classificationRecord(input, signal),
		Signal:         signal,
		Jobs: []triage.JobResult{{
			Job: triage.JobEvidence{ID: "123", Complete: true, Lines: []string{"legacy evidence"}},
			Matches: []triage.Match{{
				ClassifierID: "github-pages", Matched: true, Disposition: harness.Transient,
			}},
		}},
	}
	// This simulates a historical journal without policy metadata. Its identity
	// must use a historical policy rather than the current classification policy.
	assessment.Classification.ID = classificationID(input.Finding.ID, input.ObservationRef, "triage-v14", signal.ClassifierID)
	for range 2 {
		_, createDocumentErr := store.CreateDocument(t.Context(), "classification-evidence", assessment.Classification.ID, assessment)
		if createDocumentErr != nil {
			t.Fatalf("write historical assessment: %v", createDocumentErr)
		}
	}
	// An unrelated newer observation must never supply this assessment's URL.
	_, createDocumentErr2 := store.CreateDocument(t.Context(), "repository_observation", "newer", map[string]any{"failed_runs": []any{}})
	if createDocumentErr2 != nil {
		t.Fatalf("write newer observation: %v", createDocumentErr2)
	}

	service := &Service{store: store}
	for range 2 {
		migrateClassifierHistoryDone, migrateClassifierHistoryErr := service.MigrateClassifierHistory(t.Context())
		if migrateClassifierHistoryErr != nil || !migrateClassifierHistoryDone {
			t.Fatalf("migrate saved assessments: done=%t, error=%v", migrateClassifierHistoryDone, migrateClassifierHistoryErr)
		}
	}

	watermark, err := store.ClassifierWatermark(t.Context())
	if err != nil {
		t.Fatalf("read migration watermark: %v", err)
	}

	page, err := store.ClassifierPage(t.Context(), classifierstats.Query{
		From: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		To:   time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		AsOf: watermark, Limit: 25,
	})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("read migrated matches: %+v, %v", page, err)
	}

	row := page.Items[0]
	if row.Classifier != "github-pages" || row.PolicyRevision != "legacy-unknown" || row.Attempt.RunID != 1 {
		t.Fatalf("migration rewrote historical identity: %+v", row)
	}

	detail, err := store.ClassifierDetail(t.Context(), row.ID)
	if err != nil {
		t.Fatalf("read migrated evidence: %v", err)
	}

	var inputEvidence triage.JobEvidence

	unmarshalErr := json.Unmarshal(detail.Evaluation.Input, &inputEvidence)
	if unmarshalErr != nil {
		t.Fatalf("decode migrated evidence: %v", unmarshalErr)
	}

	if len(inputEvidence.Lines) != 1 {
		t.Fatalf("migrated line count = %d, want 1", len(inputEvidence.Lines))
	}

	if inputEvidence.Lines[0] != "legacy evidence" {
		t.Fatalf("migration replaced saved input: %+v, %v", inputEvidence, unmarshalErr)
	}
}
