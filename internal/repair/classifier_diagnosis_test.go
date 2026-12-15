package repair

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type diagnosisFile struct {
	repo, sha, path string
	data            []byte
}

func (f diagnosisFile) RawContentsBounded(_ context.Context, repo, path, sha string, limit int64) ([]byte, error) {
	if repo != f.repo || path != f.path || sha != f.sha || limit != int64(len(f.data)) {
		return nil, io.ErrUnexpectedEOF
	}

	return f.data, nil
}

func TestRepairReceivesOriginalClassifierDiagnosis(t *testing.T) {
	target := "snapcrafters/signal-desktop"
	run := observation.WorkflowRun{Repository: target, ID: 47102455765, Attempt: 25}
	source := operation.ClassificationSource{FindingID: "finding-patch", RunID: run.ID, RunAttempt: run.Attempt, ObservationRef: "original", ObservedAt: time.Date(2026, 12, 7, 3, 32, 57, 0, time.UTC)}
	id := source.ClassificationID(target)

	data, err := json.Marshal(operation.AgentSession{Model: "triage", Status: "completed", Result: "Hunk #1 failed at 147."})
	if err != nil {
		t.Fatal(err)
	}

	ref := operation.PublicEvidenceRef{Kind: operation.PublicEvidenceSession, Name: "job-42-retry-session.json", Digest: operation.PayloadDigest(data), Size: len(data)}
	file := databranch.PublicEvidence{Ref: ref, Member: ref.MemberPath(), EventID: "evt-classification"}
	op := databranch.Operation{
		ID: id, Kind: operation.KindClassify, Outcome: operation.OutcomeCompleted, Subject: operation.Subject{Repository: target, FindingID: source.FindingID},
		ClassificationResult: &operation.ClassificationResult{Source: source, Disposition: observation.NonTransient, Confidence: 0.9}, PublicEvidence: []databranch.PublicEvidence{file},
	}
	revision := databranch.Revision{SHA: "revision", Dashboard: databranch.Dashboard{Operations: []databranch.Operation{op}}}
	request := Request{Run: operation.Run{Repository: "clwsgruk/snapforge"}, Finding: observation.Finding{
		Kind: "failed-run", ID: source.FindingID, Repository: target, Status: observation.FindingOpen,
		SourceURL: run.AttemptURL(), ObservationRef: source.ObservationRef, LastSeenAt: source.ObservedAt,
	}, Classification: observation.Classification{ClassifierID: operation.ClassifierAgentID, Disposition: observation.NonTransient, Confidence: 0.9}}
	reader := diagnosisFile{repo: request.Run.Repository, sha: revision.SHA, path: databranch.EvidencePath(id, file.EventID, file.Member), data: data}
	check := func(want []string) {
		t.Helper()

		admitted := request

		existing := len(admitted.Classification.Evidence)
		if err := addClassifierDiagnosis(t.Context(), reader, revision, &admitted); err != nil || !slices.Equal(admitted.Classification.Evidence[existing:], want) {
			t.Fatalf("repair evidence %v, error %v", admitted.Classification.Evidence, err)
		}
	}
	want := []string{ref.Name + "\nHunk #1 failed at 147."}
	check(want) // Exact observation in an older snapshot.

	request.Finding.ObservationRef = "next scan"

	check(nil)

	request.Classification.Evidence = []string{databranch.OperationPath(id)}

	check(want) // A later scan explicitly reused the verdict.

	request.Finding.SourceURL = ""
	bad := op
	verdict := *op.ClassificationResult
	verdict.Source.RunAttempt = 0
	bad.ClassificationResult = &verdict
	bad.ID = verdict.Source.ClassificationID(target)
	assessment := request.Classification

	assessment.Evidence = []string{databranch.OperationPath(bad.ID)}
	if diagnosisOwner(bad, request.Finding, assessment) {
		t.Fatal("matched missing attempt URLs")
	}

	run.Attempt++
	request.Finding.SourceURL = run.AttemptURL()

	check(nil)

	run.Attempt--
	request.Finding.SourceURL = run.AttemptURL()

	reader.data[0] = ' '
	if err := addClassifierDiagnosis(t.Context(), reader, revision, &request); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("accepted substituted session: %v", err)
	}
}
