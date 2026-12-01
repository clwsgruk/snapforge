package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

type stubClassifier struct {
	signals []triage.Signal
	calls   int
	err     error
}

func (*stubClassifier) ID() string { return operation.ClassifierAgentID }

func (s *stubClassifier) Classify(_ context.Context, _ triage.Input) (triage.Signal, error) {
	s.calls++

	return s.signals[s.calls-1], s.err
}

func TestClassificationRequiresCompleteInconclusiveJobsAndConsensus(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		jobCount := hegel.Draw(ht, hegel.Integers(2, 5))
		variant := hegel.Draw(ht, hegel.Integers(0, 5))
		finding := observation.Finding{
			ID: "finding-test", Repository: "snapcrafters/test", ObservationRef: "scan:fixture",
		}
		input := triage.AssessmentInput{
			Finding: finding, ObservationRef: finding.ObservationRef, Complete: true,
			AssessedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		}
		classifier := &stubClassifier{}

		for index := range jobCount {
			input.Jobs = append(input.Jobs, triage.JobEvidence{
				ID: strconv.Itoa(index + 1), Conclusion: "failure", Complete: true,
				Lines: []string{"an unmatched failure"}, EvidenceVersion: triage.EvidenceVersion,
				LineSources: []triage.LineSource{{Line: 1, Segment: 1}},
			})
			classifier.signals = append(classifier.signals, triage.Signal{
				Matched: true, Disposition: observation.NonTransient, Confidence: 0.95,
				Summary: "unpublished-model-output", Evidence: []string{"unpublished-model-output"},
			})
		}

		switch variant {
		case 1:
			classifier.signals[0].Disposition = observation.Transient
		case 2:
			classifier.signals[0].Confidence = 0.7
		case 3:
			input.Jobs[0].OmittedDiagnostics = true
		case 4:
			input.Jobs[0].Conclusion = "cancelled"
		case 5:
			classifier.err = triage.ErrProviderRefusal
		}

		source := operation.ClassificationSource{
			FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: input.AssessedAt,
			PolicyRevision: triage.PolicyRevision, RunID: 7, RunAttempt: 1,
			HeadSHA: strings.Repeat("a", 40), WorkflowPath: ".github/workflows/check.yml",
			EvidenceDigest: "sha256:" + strings.Repeat("b", 64),
			AssessmentID:   triage.AssessmentID(finding.ID, finding.ObservationRef, "unclassified-jobs"),
		}

		verdict, outcome := classifyEvidence(t.Context(), source, input, classifier)
		if variant == 3 || variant == 4 {
			if verdict != nil || classifier.calls != 0 || outcome != operation.OutcomeStaleBinding {
				ht.Fatalf("incomplete/cancelled jobs reached the agent: calls = %d, outcome = %v", classifier.calls, outcome)
			}

			return
		}

		if variant == 5 {
			if verdict != nil || classifier.calls != 1 || outcome != operation.OutcomeProviderRefusal {
				ht.Fatalf("provider refusal did not stop the job: calls = %d, outcome = %v", classifier.calls, outcome)
			}

			return
		}

		want := observation.NonTransient
		if variant != 0 {
			want = observation.Unknown
		}

		if verdict == nil || verdict.Disposition != want || classifier.calls != jobCount || outcome != operation.OutcomeCompleted {
			ht.Fatalf("inconsistent consensus: got %+v, want %s with %d calls, got %d", verdict, want, jobCount, classifier.calls)
		}

		encoded, err := json.Marshal(verdict)
		if err != nil || strings.Contains(string(encoded), "unpublished-model-output") {
			ht.Fatalf("verdict encoding included private output: %s (err = %v)", encoded, err)
		}
	})
}

func TestClassifierRerunRoutesThroughTheBoundMonitor(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		variant := hegel.Draw(ht, hegel.Integers(0, 4))
		repo := "snapcrafters/test"
		observed := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
		finding := observation.Finding{
			ID: "finding-test", Repository: repo, ObservationRef: "scan:fixture", Kind: "failed-run",
			LastSeenAt: observed, Status: observation.FindingOpen,
			SourceURL: "https://github.com/snapcrafters/test/actions/runs/7/attempts/1",
		}
		source := operation.ClassificationSource{
			FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: observed,
			PolicyRevision: triage.PolicyRevision, RunID: 7, RunAttempt: 1,
			HeadSHA: strings.Repeat("a", 40), WorkflowPath: ".github/workflows/check.yml",
			EvidenceDigest: "sha256:" + strings.Repeat("b", 64),
			AssessmentID:   triage.AssessmentID(finding.ID, finding.ObservationRef, "unclassified-job"),
		}
		worker := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.ClassificationWorkflow, ID: 22, Attempt: 1}
		monitor := operation.Run{Repository: worker.Repository, Workflow: "monitor.yml", ID: 21, Attempt: 1}
		verdict := operation.ClassificationResult{Source: source, Disposition: observation.Transient, Confidence: 0.9}
		op := snapshot.Operation{
			ID: source.ClassificationID(repo), Subject: operation.Subject{Repository: repo, FindingID: finding.ID},
			Kind: operation.KindClassify, Status: operation.StatusSucceeded, ClassificationResult: &verdict,
			Phases: []snapshot.Phase{{Run: worker, Status: snapshot.PhaseSuccess}},
		}
		effectID, _ := operation.AutomaticEffectIDs(repo, finding.ID)
		d := snapshot.Dashboard{
			LastScan: &snapshot.Scan{ID: "scan-21", Run: monitor, Status: snapshot.ScanComplete},
			Coverage: []snapshot.RepositoryCoverage{{Repository: repo, ScanID: "scan-21", CollectedAt: observed}},
			Findings: []observation.Finding{finding},
			Classifications: []observation.Classification{{
				ID:        operation.AssessmentID(source.FindingID, source.ObservationRef, source.PolicyRevision, operation.ClassifierAgentID),
				FindingID: finding.ID, Repository: repo, Authoritative: true, Disposition: observation.Transient, CreatedAt: observed,
			}},
			Operations: []snapshot.Operation{op, {ID: effectID}, {ID: "not-this-effect"}},
		}

		switch variant {
		case 1:
			worker.Attempt++
		case 2:
			d.Coverage[0].Stale = true
		case 3:
			d.Classifications[0].Authoritative = false
		case 4:
			d.Operations[0].ClassificationResult.Disposition = observation.NonTransient
		}

		run, scoped, ok := classificationEffectRoute(d, op.ID, worker)
		if variant != 0 {
			if ok {
				ht.Fatal("stale, unbound or unauthoritative verdict can dispatch a rerun")
			}

			return
		}

		if !ok || run != monitor || len(scoped.Operations) != 1 || scoped.Operations[0].ID != effectID {
			ht.Fatalf("classifier failed to scope rerun to its monitor and finding: %+v %+v", run, scoped.Operations)
		}
	})
}
