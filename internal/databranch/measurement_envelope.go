package databranch

import (
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// MeasurementEnvelope records the result of a data-branch measurement attempt.
func MeasurementEnvelope(run operation.Run, result MeasureResult, measureErr error, occurredAt time.Time) operation.Envelope {
	expected := operation.Expected{
		OperationID: fmt.Sprintf("op-measure-%d", run.ID), Kind: operation.KindMeasure, Run: run,
		StepOutcome: operation.StepSuccess, OccurredAt: occurredAt,
	}
	if measureErr != nil {
		expected.StepOutcome = operation.StepFailure

		return operation.FailureRecord(expected, measureErr)
	}

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-measure-%d-%d", run.ID, run.Attempt),
		OperationID: expected.OperationID, Kind: operation.KindMeasure, Run: &run,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: occurredAt,
		Reason:  fmt.Sprintf("Measured data head %s: %d files, %d commits, %d reachable bytes", result.Measure.HeadSHA, result.Measure.FileCount, result.Measure.CommitCount, result.Measure.ReachableHistoryBytes),
		Measure: &result.Measure,
	}
}
