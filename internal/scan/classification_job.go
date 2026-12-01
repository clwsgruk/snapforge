package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// ErrClassificationDispatch identifies invalid worker dispatch coordinates.
var ErrClassificationDispatch = errors.New("invalid classification workflow dispatch")

var errClassificationSetup = errors.New("classification setup is missing a valid step outcome or provider status")

// ClassificationSetupOutcome maps the recorded runner and provider setup to a
// classification outcome. An empty outcome means setup is ready to classify.
func ClassificationSetupOutcome(sandbox, provider operation.StepOutcome, providerStatus string) (operation.Outcome, error) {
	switch sandbox {
	case operation.StepFailure, operation.StepCancelled, operation.StepSkipped:
		return operation.OutcomeWorkerError, nil
	case operation.StepSuccess:
	default:
		return "", errClassificationSetup
	}

	switch provider {
	case operation.StepFailure, operation.StepCancelled, operation.StepSkipped:
		return operation.OutcomeWorkerError, nil
	case operation.StepSuccess:
	default:
		return "", errClassificationSetup
	}

	switch providerStatus {
	case "ready":
		return "", nil
	case "provider-unavailable":
		return operation.OutcomeProviderUnavailable, nil
	default:
		return "", errClassificationSetup
	}
}

// ClassificationJob binds a classification report to its reservation and Actions run.
type ClassificationJob struct {
	OperationID  string
	Subject      operation.Subject
	Run          operation.Run
	Output       string
	GitHubOutput string
}

// ValidateDispatch rejects incomplete or invalid reservation coordinates.
func (j ClassificationJob) ValidateDispatch() error {
	if !operation.ValidIdentifier(j.OperationID) || !operation.ValidRepository(j.Subject.Repository) ||
		!operation.ValidIdentifier(j.Subject.FindingID) {
		return ErrClassificationDispatch
	}

	return nil
}

// Write reports a classification outcome as a public worker envelope.
func (j ClassificationJob) Write(classification *operation.ClassificationResult, outcome operation.Outcome, occurredAt time.Time) error {
	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, Kind: operation.KindClassify, OperationID: j.OperationID,
		EventID: fmt.Sprintf("evt-classify-%d-%d", j.Run.ID, j.Run.Attempt),
		Run:     &j.Run, OccurredAt: occurredAt.UTC(), Subject: j.Subject,
		Status: outcome.Status(), Outcome: outcome, Reason: operation.ClassificationReason(outcome),
		Classification: classification,
	}
	if err := event.Validate(); err != nil {
		return ErrClassificationDispatch
	}

	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(j.Output, data); err != nil {
		return err
	}

	// The summary is best effort. Publication depends on the envelope and outputs.
	_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Read-only classification\n\nOutcome: %s\n", event.Outcome))

	return workerprocess.AppendGitHubOutputs(j.GitHubOutput, map[string]string{
		"event-id": event.EventID, "run-attempt": strconv.Itoa(j.Run.Attempt),
	})
}

// ClassifyReserved checks the live failed attempt against a published reservation
// before collecting a verdict and verifies the run again before accepting it.
func (s *Service) ClassifyReserved(ctx context.Context, dashboard snapshot.Dashboard, operationID string, subject operation.Subject,
	newClassifier func() (triage.Classifier, error),
) (*operation.ClassificationResult, operation.Outcome) {
	reservation, found := classificationReservation(dashboard, operationID, subject)
	if !found {
		return nil, operation.OutcomeStaleBinding
	}

	finding, current := snapshot.CurrentClassificationSource(dashboard, reservation)
	if !current {
		return nil, operation.OutcomeStaleBinding
	}

	source := *reservation.ClassificationSource

	input, err := s.ClassificationEvidence(ctx, finding, source)
	if errors.Is(err, ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	classifier, err := newClassifier()
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	verdict, outcome := classifyEvidence(ctx, source, input, classifier)
	if verdict == nil {
		return nil, outcome
	}

	err = s.VerifyClassificationRun(ctx, finding, source)
	if errors.Is(err, ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	return verdict, outcome
}

func classificationReservation(dashboard snapshot.Dashboard, operationID string, subject operation.Subject) (snapshot.Operation, bool) {
	for _, item := range dashboard.Operations {
		if item.ID == operationID && item.Subject == subject &&
			item.Kind == operation.KindClassify && item.Status == operation.StatusPending && len(item.Phases) == 0 {
			return item, true
		}
	}

	return snapshot.Operation{}, false
}

func classifyEvidence(ctx context.Context, source operation.ClassificationSource, input triage.AssessmentInput, classifier triage.Classifier) (*operation.ClassificationResult, operation.Outcome) {
	baseline, err := triage.New(triage.Registry(), nil).Assess(ctx, input)
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	if !baseline.AgentRequired || baseline.PolicyRevision != source.PolicyRevision ||
		!source.MatchesAssessment(input.Finding.Repository, baseline.Classification) {
		return nil, operation.OutcomeStaleBinding
	}

	assessment, err := triage.New(triage.Registry(), classifier).Assess(ctx, input)
	switch {
	case errors.Is(err, triage.ErrProviderRefusal):
		return nil, operation.OutcomeProviderRefusal
	case errors.Is(err, triage.ErrProviderUnavailable):
		return nil, operation.OutcomeProviderUnavailable
	case err != nil:
		return nil, operation.OutcomeWorkerError
	}

	result := operation.ClassificationResult{
		Source: source, Confidence: assessment.Classification.Confidence, Disposition: observation.Unknown,
	}
	if assessment.Classification.Authoritative && !assessment.ReviewRequired {
		result.Disposition = assessment.Classification.Disposition
	}

	if result.Validate() != nil {
		return nil, operation.OutcomeWorkerError
	}

	return &result, operation.OutcomeCompleted
}
