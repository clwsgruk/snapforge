package agent

import (
	"context"
	"errors"
	"os/exec"
)

type stageFailure struct {
	stage string
	cause error
}

func (e *stageFailure) Error() string { return "agent failed at " + e.stage }
func (e *stageFailure) Unwrap() error { return e.cause }

// FailureStage returns a fixed stage safe for public diagnostics, or an
// empty string when the error did not originate at a labeled agent boundary.
func FailureStage(err error) string {
	if failure, ok := errors.AsType[*stageFailure](err); ok {
		return failure.stage
	}

	return ""
}

// ResultDiagnostic returns only a decoder-authored message suitable for public evidence.
func ResultDiagnostic(err error) string {
	failure, ok := errors.AsType[*stageFailure](err)
	if !ok {
		return ""
	}

	switch failure.stage {
	case "agent-result-missing":
		return "The repair agent did not write result.json."
	case "agent-result-contract":
		if reason, ok := errors.AsType[resultDiagnostic](failure.cause); ok {
			return string(reason)
		}

		return "result.json does not match the maintenance result contract."
	default:
		return ""
	}
}

func containerFailure(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "agent-deadline"
	}

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if stage := classifierRetryStage(exit.ExitCode()); stage != "" {
			return stage
		}

		switch exit.ExitCode() {
		case 64:
			return "agent-task-contract"
		case 65:
			return "agent-answer-too-large"
		case 66:
			return "agent-key-mount"
		case 70:
			return "agent-opencode"
		case 72:
			return "agent-result-missing"
		case 71:
			return "agent-answer-credential"
		}
	}

	return "agent-container"
}

func classifierRetryStage(code int) string {
	switch code {
	case 67:
		return "agent-answer-missing"
	case 68:
		return "agent-answer-json"
	case 69:
		return "agent-answer-fields"
	default:
		return ""
	}
}
