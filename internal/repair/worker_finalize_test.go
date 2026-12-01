package repair

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func TestRepairFinalization(t *testing.T) {
	valid := buildStagedRepairFixture(t)
	tests := []struct {
		name          string
		modify        func(*Finalization, *operation.Envelope)
		outcome       operation.Outcome
		artifactCount int
	}{
		{name: "preserves exact candidate and stats uploads", outcome: operation.OutcomeValidated, artifactCount: 2},
		{
			name: "allows absent optional stats", outcome: operation.OutcomeValidated, artifactCount: 1,
			modify: func(f *Finalization, e *operation.Envelope) {
				e.Evidence = e.Evidence[:1]
				f.Stats = EvidenceUpload{}
			},
		},
		{
			name: "candidate upload failed", outcome: operation.OutcomeWorkerError,
			modify: func(f *Finalization, _ *operation.Envelope) { f.Candidate.Outcome = operation.StepFailure },
		},
		{
			name: "candidate ID missing", outcome: operation.OutcomeWorkerError,
			modify: func(f *Finalization, _ *operation.Envelope) { f.Candidate.ID = "" },
		},
		{
			name: "stats ID malformed", outcome: operation.OutcomeWorkerError,
			modify: func(f *Finalization, _ *operation.Envelope) { f.Stats.ID = "0x21" },
		},
		{
			name: "stats upload skipped", outcome: operation.OutcomeWorkerError,
			modify: func(f *Finalization, _ *operation.Envelope) { f.Stats.Outcome = operation.StepSkipped },
		},
		{
			name: "candidate attempt mismatch", outcome: operation.OutcomeWorkerError,
			modify: func(_ *Finalization, e *operation.Envelope) { e.Evidence[0].RunAttempt++ },
		},
		{
			name: "candidate digest mismatch", outcome: operation.OutcomeWorkerError,
			modify: func(_ *Finalization, e *operation.Envelope) { e.Evidence[0].Digest = e.Evidence[1].Digest },
		},
		{
			name: "stats reference mismatch", outcome: operation.OutcomeWorkerError,
			modify: func(_ *Finalization, e *operation.Envelope) { e.Evidence[1].Name = "different-statistics" },
		},
		{
			name: "duplicate candidate reference", outcome: operation.OutcomeWorkerError,
			modify: func(_ *Finalization, e *operation.Envelope) { e.Evidence = append(e.Evidence, e.Evidence[0]) },
		},
		{
			name: "duplicate upload IDs", outcome: operation.OutcomeWorkerError,
			modify: func(f *Finalization, _ *operation.Envelope) { f.Stats.ID = f.Candidate.ID },
		},
		{
			name:   "envelope attempt mismatch",
			modify: func(_ *Finalization, e *operation.Envelope) { e.Run.Attempt++ },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			final, source, request := finalizationFixture(t, valid)
			if test.modify != nil {
				test.modify(&final, &source)
			}

			if err := workerprocess.WriteEnvelope(final.InputPath, source); err != nil {
				t.Fatalf("write normalized envelope fixture: %v", err)
			}

			err := final.Write(request)
			if test.outcome == "" {
				if err == nil {
					t.Fatal("finalized an envelope from another attempt")
				}

				if _, err := os.Stat(final.OutputPath); !os.IsNotExist(err) {
					t.Fatalf("mismatched result produced an output: %v", err)
				}

				return
			}

			if err != nil {
				t.Fatalf("finalize normalized repair: %v", err)
			}

			assertRepairFinalization(t, final, source, request, test.outcome, test.artifactCount)
		})
	}
}

func finalizationFixture(t *testing.T, valid stagedRepairFixture) (Finalization, operation.Envelope, Request) {
	t.Helper()

	directory := t.TempDir()
	stats := []byte("{\"attempts\": []}\n")
	final := Finalization{
		InputPath: filepath.Join(directory, "normalized.json"), OutputPath: filepath.Join(directory, "envelope.json"),
		CandidatePath: valid.archive, StatsPath: filepath.Join(directory, "stats.json"),
		GitHubOutput: filepath.Join(directory, "github-output"),
		Candidate:    EvidenceUpload{Outcome: operation.StepSuccess, ID: "101"},
		Stats:        EvidenceUpload{Outcome: operation.StepSuccess, ID: "102"},
	}

	if err := os.WriteFile(final.StatsPath, stats, 0o600); err != nil {
		t.Fatalf("write statistics fixture: %v", err)
	}

	envelope := valid.validation
	run := *envelope.Run
	envelope.Run = &run
	envelope.Evidence = []operation.EvidenceRef{
		{
			Kind: candidateEvidenceKind, Name: repairEvidenceName(candidateEvidenceKind, envelope.OperationID, run),
			Digest: valid.validation.Evidence[0].Digest, RunID: run.ID, RunAttempt: run.Attempt,
			ExpiresAt: valid.validation.Evidence[0].ExpiresAt, Redacted: true,
		},
		{
			Kind: statisticsEvidenceKind, Name: repairEvidenceName(statisticsEvidenceKind, envelope.OperationID, run),
			Digest: digestStageFixture(stats), RunID: run.ID, RunAttempt: run.Attempt,
			ExpiresAt: valid.validation.Evidence[0].ExpiresAt, Redacted: true,
		},
	}
	request := Request{
		OperationID: envelope.OperationID, Run: run,
		Finding: observation.Finding{ID: envelope.Subject.FindingID, Repository: envelope.Subject.Repository},
	}

	return final, envelope, request
}

func assertRepairFinalization(t *testing.T, final Finalization, source operation.Envelope, request Request, outcome operation.Outcome, count int) {
	t.Helper()

	data, err := os.ReadFile(final.OutputPath)
	if err != nil {
		t.Fatalf("read finalized envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != outcome || len(envelope.Evidence) != count || !envelope.OccurredAt.Equal(source.OccurredAt) {
		t.Fatalf("unexpected final envelope %#v: %v", envelope, err)
	}

	if outcome == operation.OutcomeWorkerError {
		if envelope.EligibleForStaging() || !envelope.OperatorRetryAllowed {
			t.Fatalf("worker error did not block staging and allow retry: %#v", envelope)
		}
	} else if !envelope.EligibleForStaging() || envelope.EventID != source.EventID || envelope.Evidence[0].ArtifactID != 101 ||
		(count == 2 && envelope.Evidence[1].ArtifactID != 102) {
		t.Fatalf("finalization did not preserve validation and bind uploads: %#v", envelope)
	}

	outputs, err := os.ReadFile(final.GitHubOutput)
	if err != nil || !strings.Contains(string(outputs), "event-id="+envelope.EventID+"\n") ||
		!strings.Contains(string(outputs), "run-attempt=2\n") {
		t.Fatalf("unexpected Actions outputs %q: %v", outputs, err)
	}

	if err := final.Write(request); err != nil {
		t.Fatalf("replay repair evidence finalization: %v", err)
	}

	replayed, err := os.ReadFile(final.OutputPath)
	if err != nil || !bytes.Equal(data, replayed) {
		t.Fatalf("replayed finalization changed the event bytes: %v", err)
	}
}
