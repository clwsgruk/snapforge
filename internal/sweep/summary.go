package sweep

import (
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// Summary builds the terminal envelope for one recovery attempt.
func Summary(recorder operation.Run, result Result, sweepErr error, occurredAt time.Time) operation.Envelope {
	expected := operation.Expected{
		OperationID: fmt.Sprintf("op-sweep-%d", recorder.ID), Kind: operation.KindSweep, Run: recorder,
		RecordedBy: &recorder, StepOutcome: operation.StepSuccess, OccurredAt: occurredAt,
	}
	if sweepErr != nil {
		expected.StepOutcome = operation.StepFailure

		return operation.FailureRecord(expected, sweepErr)
	}

	reason := fmt.Sprintf("Checked %d outstanding operations; recorded %d recovered outcomes; %d await reconciliation; data head %s",
		result.Outstanding, len(result.Events), result.Awaiting, result.DashboardSHA)
	if len(result.TruncatedWorkflows) > 0 {
		reason += "; run discovery reached its page limit for " + strings.Join(result.TruncatedWorkflows, ", ")
	}

	if result.LookupIssues > 0 {
		reason += fmt.Sprintf("; %d unavailable or mismatched metadata lookups (%s)", result.LookupIssues, strings.Join(result.LookupDiagnostics, ", "))
	}

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-sweep-%d-%d", recorder.ID, recorder.Attempt),
		OperationID: expected.OperationID, Kind: operation.KindSweep, Run: &recorder, RecordedBy: &recorder,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: occurredAt,
		Reason: operation.Diagnostic(reason),
	}
}
