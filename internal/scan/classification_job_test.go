package scan

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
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
		input, classifier := newClassificationFixture(jobCount)
		finding := input.Finding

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

func newClassificationFixture(jobCount int) (triage.AssessmentInput, *stubClassifier) {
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

	return input, classifier
}
