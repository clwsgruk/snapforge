package ledger

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// normalizeRecoveredArtifact verifies both runs involved in a sweep-recorded
// outcome. The artifact must come from the recorded_by sweep attempt, while the
// terminal transition must match the original run's independently verified
// dispatch and attempt. This prevents a sweep artifact from naming an arbitrary
// operation or from attributing an outcome to a different worker run.
func (c Collector) normalizeRecoveredArtifact(ctx context.Context, event operation.Envelope, latest ActionsRun, compared map[string]bool) (operation.Envelope, error) {
	if !event.IsRecovered() || event.Run == nil {
		return operation.Envelope{}, fmt.Errorf("%w: recovered outcome requires an original run and a non-sweep kind", ErrArtifactBinding)
	}

	if _, err := expectedRunWorkflow(operation.KindSweep, latest.Workflow); err != nil {
		return operation.Envelope{}, err
	}

	recorder, err := c.verifiedRecordedAttempt(ctx, latest, *event.RecordedBy, compared)
	if err != nil {
		return operation.Envelope{}, err
	}

	originalLatest, err := c.API.workflowRun(ctx, event.Run.ID, 0)
	if err != nil {
		return operation.Envelope{}, err
	}

	// The reducer binds automatic recovery to the one admitted attempt.
	// Subsequent runs of that workflow cannot obtain a second admission.
	if originalLatest.Workflow != operation.AutomaticEffectWorkflow {
		if err := c.API.verifyRunCached(ctx, originalLatest, compared); err != nil {
			return operation.Envelope{}, err
		}

		if event.Run.Attempt < originalLatest.Attempt {
			return operation.Envelope{}, fmt.Errorf("%w: original attempt has been superseded by attempt %d", ErrArtifactBinding, originalLatest.Attempt)
		}
	}

	original, err := c.verifiedRecordedAttempt(ctx, originalLatest, *event.Run, compared)
	if err != nil {
		return operation.Envelope{}, err
	}

	if original.Status != "completed" || original.Conclusion == "" || event.Outcome != operation.RecoveryOutcome(original.Conclusion) {
		return operation.Envelope{}, fmt.Errorf("%w: recovered outcome does not match the original attempt's conclusion", ErrArtifactBinding)
	}

	expected, err := expectedForEnvelopeRun(original, event.Kind)
	if err != nil {
		return operation.Envelope{}, err
	}

	recordedBy := operation.Run{Repository: recorder.Repository, Workflow: recorder.Workflow, ID: recorder.ID, Attempt: recorder.Attempt}
	expected.RecordedBy = &recordedBy
	// Sweep carries no worker intent. The original attempt above supplies the binding.
	expected.IntentDigest = ""

	expectedActor := auditActorForRun(recorder)
	if event.Actor != "" && event.Actor != expectedActor {
		return operation.Envelope{}, fmt.Errorf("%w: recovered actor does not match the recording sweep", ErrArtifactBinding)
	}

	encoded, err := json.Marshal(event)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("encode recovered envelope for binding verification: %w", err)
	}

	_, err = operation.Normalize(encoded, expected)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("%w: recovered outcome binding: %w", ErrArtifactBinding, err)
	}

	// Only the Actions API supplies the time, conclusion, binding and budget
	// of a missing worker outcome. The trusted sweep locates the attempt.
	canonical, err := operation.RecoveredRecord(expected, event.Outcome, "")
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("%w: synthesize recovered outcome: %w", ErrArtifactBinding, err)
	}

	if event.EventID != canonical.EventID {
		return operation.Envelope{}, fmt.Errorf("%w: recovered event ID does not match the original attempt", ErrArtifactBinding)
	}

	canonical.Actor = expectedActor

	return canonical, nil
}

// verifiedRecordedAttempt resolves an exact attempt after checking the latest
// run identity. Authorization and trusted provenance come from that attempt.
func (c Collector) verifiedRecordedAttempt(ctx context.Context, latest ActionsRun, wanted operation.Run, compared map[string]bool) (ActionsRun, error) {
	if wanted.Repository != latest.Repository || wanted.Workflow != latest.Workflow || wanted.ID != latest.ID ||
		wanted.Attempt < 1 || wanted.Attempt > latest.Attempt {
		return ActionsRun{}, fmt.Errorf("%w: recorded run attempt does not belong to the producing run", ErrArtifactBinding)
	}

	verified, err := c.API.workflowRun(ctx, latest.ID, wanted.Attempt)
	if err != nil {
		return ActionsRun{}, err
	}

	if err := c.API.verifyRunCached(ctx, verified, compared); err != nil {
		return ActionsRun{}, err
	}

	if !sameRun(wanted, operation.Run{Repository: verified.Repository, Workflow: verified.Workflow, ID: verified.ID, Attempt: verified.Attempt}) {
		return ActionsRun{}, fmt.Errorf("%w: Actions API returned a different run attempt", ErrArtifactBinding)
	}

	return verified, nil
}
