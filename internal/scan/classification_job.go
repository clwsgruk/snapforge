package scan

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// ErrClassificationDispatch identifies invalid worker dispatch coordinates.
var ErrClassificationDispatch = errors.New("invalid classification workflow dispatch")

// ClassificationJob binds a classification report to its reservation and Actions run.
type ClassificationJob struct {
	OperationID    string
	Subject        operation.Subject
	Run            operation.Run
	Output         string
	GitHubOutput   string
	PublicEvidence []operation.PublicEvidenceRef
}

// Write reports a classification outcome as a public worker envelope.
func (j ClassificationJob) Write(classification *operation.ClassificationResult, outcome operation.Outcome, occurredAt time.Time) error {
	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, Kind: operation.KindClassify, OperationID: j.OperationID,
		EventID: operation.RequestEventID(operation.KindClassify, j.OperationID, j.Run),
		Run:     &j.Run, OccurredAt: occurredAt.UTC(), Subject: j.Subject,
		Status: outcome.Status(), Outcome: outcome, Reason: operation.ClassificationReason(outcome),
		Classification: classification, PublicEvidence: j.PublicEvidence,
	}

	data, err := operation.Encode(event)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(j.Output, data); err != nil {
		return err
	}

	// The summary is best effort. Publication depends on the envelope and outputs.
	_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Read-only classification\n\nOutcome: %s\n", event.Outcome))

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"event-id": event.EventID, "run-attempt": strconv.Itoa(j.Run.Attempt), "payload-digest": operation.PayloadDigest(data),
	})
}

// ClassifyReserved checks the live failed attempt against a published reservation
// before collecting a verdict and verifies the run again before accepting it.
// A worker error includes a fixed public stage label, with no underlying detail.
func (s *Service) ClassifyReserved(ctx context.Context, dashboard databranch.Dashboard, operationID string, subject operation.Subject,
	newClassifier func() (triage.Classifier, error),
) (*operation.ClassificationResult, operation.Outcome, string) {
	reservation, found := classificationReservation(dashboard, operationID, subject)
	if !found {
		return nil, operation.OutcomeStaleBinding, ""
	}

	finding, current := databranch.CurrentClassificationSource(dashboard, reservation)
	if !current {
		return nil, operation.OutcomeStaleBinding, ""
	}

	source := *reservation.ClassificationSource

	input, err := s.ClassificationEvidence(ctx, finding, source)
	if errors.Is(err, ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding, ""
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError, "evidence-acquisition"
	}

	classifier, err := newClassifier()
	if err != nil {
		return nil, operation.OutcomeWorkerError, "agent-profile"
	}

	verdict, outcome, stage := classifyEvidence(ctx, source, input, classifier)
	if verdict == nil {
		return nil, outcome, stage
	}

	err = s.VerifyClassificationRun(ctx, finding, source)
	if errors.Is(err, ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding, ""
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError, "target-refresh"
	}

	return verdict, outcome, ""
}

func classificationReservation(dashboard databranch.Dashboard, operationID string, subject operation.Subject) (databranch.Operation, bool) {
	for _, item := range dashboard.Operations {
		if item.ID == operationID && item.Subject == subject &&
			item.Kind == operation.KindClassify && item.Status == operation.StatusPending && len(item.Phases) == 0 {
			return item, true
		}
	}

	return databranch.Operation{}, false
}

func classifyEvidence(ctx context.Context, source operation.ClassificationSource, input triage.AssessmentInput, classifier triage.Classifier) (*operation.ClassificationResult, operation.Outcome, string) {
	baseline, err := triage.New(triage.Registry(), nil).Assess(ctx, input)
	if err != nil {
		return nil, operation.OutcomeWorkerError, "deterministic-analysis"
	}

	if !baseline.AgentRequired || baseline.PolicyRevision != source.PolicyRevision ||
		!source.MatchesAssessment(input.Finding.Repository, baseline.Classification) {
		return nil, operation.OutcomeStaleBinding, ""
	}

	assessment, err := triage.New(triage.Registry(), classifier).Assess(ctx, input)
	switch {
	case errors.Is(err, triage.ErrProviderRefusal):
		return nil, operation.OutcomeProviderRefusal, ""
	case errors.Is(err, triage.ErrProviderUnavailable):
		return nil, operation.OutcomeProviderUnavailable, ""
	case err != nil:
		stage := triage.ClassifierFailureStage(err)
		if stage == "" {
			stage = "agent-evaluation"
		}

		return nil, operation.OutcomeWorkerError, stage
	}

	result := operation.ClassificationResult{
		Source: source, Confidence: assessment.Classification.Confidence, Disposition: observation.Unknown,
	}
	if assessment.Classification.Authoritative && !assessment.ReviewRequired {
		result.Disposition = assessment.Classification.Disposition
	}

	if result.Validate() != nil {
		return nil, operation.OutcomeWorkerError, "verdict-validation"
	}

	return &result, operation.OutcomeCompleted, ""
}
