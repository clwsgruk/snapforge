package maintenance

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
)

// RuntimeStatus reports the durable engine state.
func (s *Service) RuntimeStatus() execution.RuntimeStatus {
	executions, err := s.engine.List(100)
	if err != nil {
		return execution.RuntimeStatus{Running: s.engine.Running(), Engine: "dbos-sqlite", LastError: err.Error()}
	}

	return summarizeRuntimeStatus(s.engine.Running(), executions)
}

func summarizeRuntimeStatus(running bool, executions []execution.Projection) execution.RuntimeStatus {
	status := execution.RuntimeStatus{Running: running, Engine: "dbos-sqlite"}

	for _, item := range executions {
		if item.Kind != "repository-scan" && item.Kind != "maintenance.discovery" {
			continue
		}

		status.LastCycle = item.ID
		if !item.StartedAt.IsZero() {
			status.LastStarted = item.StartedAt.UTC().Format(time.RFC3339)
		}

		if !item.CompletedAt.IsZero() {
			status.LastFinished = item.CompletedAt.UTC().Format(time.RFC3339)
		}

		if item.Status == "failed" {
			status.LastError = item.Error
		}

		break
	}

	return status
}
