package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/validation"
)

type remediationRun struct {
	Execution execution.Projection `json:"execution"`
	Attempts  []remediationAttempt `json:"attempts"`
}

type remediationAttempt struct {
	Number      int                 `json:"number"`
	Status      string              `json:"status"`
	StartedAt   time.Time           `json:"started_at,omitzero"`
	CompletedAt time.Time           `json:"completed_at,omitzero"`
	Artifacts   []executionArtifact `json:"artifacts"`
	Validation  []attemptValidation `json:"validation"`
}

type attemptValidation struct {
	Name       string              `json:"name"`
	Status     string              `json:"status"`
	Diagnostic string              `json:"diagnostic,omitempty"`
	Logs       []executionArtifact `json:"logs"`
}

// remediationRuns follows persisted parent bindings, never artifact timestamps or
// file labels. An identical patch may legitimately belong to multiple attempts.
func (h *Handler) remediationRuns(ctx context.Context, root execution.Detail) []remediationRun {
	result := []remediationRun{}
	if h.executions == nil || h.artifacts == nil {
		return result
	}

	if root.Kind == "agent-remediation" || root.Kind == "snap-validation" {
		parent, err := h.executions.Execution(root.ParentID)
		if err != nil || parent.Kind != "remediation" || parent.Repository != root.Repository {
			return result
		}

		root = parent
	}

	queue := []execution.Detail{root}

	visited := map[string]bool{}
	for len(queue) > 0 && len(visited) < maximumRelatedExecutions {
		detail := queue[0]
		queue = queue[1:]

		if visited[detail.ID] {
			continue
		}

		visited[detail.ID] = true
		if detail.Kind == "remediation" {
			attempts := h.remediationAttempts(ctx, detail)
			if len(attempts) > 0 {
				result = append(result, remediationRun{Execution: detail.Projection, Attempts: attempts})
			}

			continue
		}

		for _, step := range detail.Steps {
			if step.ChildExecutionID == "" || visited[step.ChildExecutionID] {
				continue
			}

			child, err := h.executions.Execution(step.ChildExecutionID)
			if err == nil && child.ParentID == detail.ID {
				queue = append(queue, child)
			}
		}
	}

	return result
}

type attemptEvidence struct {
	attempt remediationAttempt
	steps   []execution.StepProjection
	checks  []validation.Result
}

func attemptNumber(name string) int {
	for _, prefix := range []string{"persist-agent-artifacts-", "persist-no-change-remediation-", "persist-validation-"} {
		if suffix, ok := strings.CutPrefix(name, prefix); ok {
			n, err := strconv.Atoi(suffix)
			if err == nil && n > 0 {
				return n
			}
		}
	}

	return 0
}

func (h *Handler) remediationAttempts(ctx context.Context, owner execution.Detail) []remediationAttempt {
	evidence := map[int]*attemptEvidence{}

	get := func(n int) *attemptEvidence {
		if evidence[n] == nil {
			evidence[n] = &attemptEvidence{attempt: remediationAttempt{Number: n, Status: "unknown", Validation: []attemptValidation{}}}
		}

		return evidence[n]
	}
	for _, step := range owner.Steps {
		if n := attemptNumber(step.Name); n > 0 {
			e := get(n)

			e.steps = append(e.steps, step)
			if e.attempt.StartedAt.IsZero() {
				e.attempt.StartedAt = step.StartedAt
			}

			if strings.HasPrefix(step.Name, "persist-no-change-remediation-") && step.Error == "" && len(step.Output) > 0 && string(step.Output) != "null" {
				e.attempt.Status = "no-change"
				e.attempt.CompletedAt = step.CompletedAt
			}

			if strings.HasPrefix(step.Name, "persist-validation-") {
				e.checks = h.attemptChecks(ctx, step.Output)
				e.attempt.CompletedAt = step.CompletedAt
			}
		}

		if step.ChildExecutionID == "" {
			continue
		}

		child, err := h.executions.Execution(step.ChildExecutionID)
		if err != nil || child.ParentID != owner.ID || child.Repository != owner.Repository ||
			(child.Kind != "agent-remediation" && child.Kind != "snap-validation") {
			continue
		}
		// These child workflow IDs end in the explicit remediation attempt
		// number. Projection.Attempts counts runtime retries, a different thing.
		index := strings.LastIndex(child.ID, ":")
		if index < 0 {
			continue
		}

		suffix := child.ID[index+1:]

		n, err := strconv.Atoi(suffix)
		if err != nil || n < 1 {
			continue
		}

		e := get(n)
		if child.Kind == "agent-remediation" {
			e.attempt.StartedAt = child.StartedAt
			if e.attempt.StartedAt.IsZero() {
				e.attempt.StartedAt = child.CreatedAt
			}
		}

		switch child.Status {
		case "failed", "cancelled":
			e.attempt.Status = child.Status
			e.attempt.CompletedAt = child.CompletedAt
		case "queued", "running", "retrying":
			e.attempt.Status = "agent-running"
			if child.Kind == "snap-validation" {
				e.attempt.Status = "validating"
			}
		}
	}

	result := make([]remediationAttempt, 0, len(evidence))
	for _, e := range evidence {
		// Restrict discovery to this attempt's persistence steps. Artifact URLs
		// still use the real owner's authorization and retention checks.
		scope := execution.Detail{Projection: execution.Projection{ID: owner.ID, Repository: owner.Repository}, Steps: e.steps}

		e.attempt.Artifacts = h.executionArtifacts(ctx, scope)
		for i := range e.attempt.Artifacts {
			e.attempt.Artifacts[i].ExecutionID = owner.ID
			e.attempt.Artifacts[i].Repository = owner.Repository
		}

		if len(e.checks) > 0 {
			e.attempt.Status = "passed"
			for _, check := range e.checks {
				if check.Status != "passed" {
					e.attempt.Status = "failed"
				}

				item := attemptValidation{Name: check.ValidatorID, Status: check.Status, Diagnostic: check.Diagnostic, Logs: []executionArtifact{}}
				for _, command := range check.Commands {
					for _, artifact := range e.attempt.Artifacts {
						if artifact.Kind == "validation-log" && artifact.Reference == command.LogPath {
							artifact.Label = command.Name
							item.Logs = append(item.Logs, artifact)
						}
					}
				}

				e.attempt.Validation = append(e.attempt.Validation, item)
			}
		}

		result = append(result, e.attempt)
	}

	sort.Slice(result, func(i, j int) bool { return result[i].Number < result[j].Number })

	return result
}

func (h *Handler) attemptChecks(ctx context.Context, output []byte) []validation.Result {
	refs := []string{}
	collectArtifactReferences(output, &refs)

	for _, ref := range refs {
		file, record, err := h.artifacts.Open(ctx, ref)
		if err != nil {
			continue
		}

		if record.Kind != "validation" {
			_ = file.Close() // Rejected records contribute no evidence.

			continue
		}

		data, readErr := io.ReadAll(io.LimitReader(file, maximumManifestSize+1))
		closeErr := file.Close()

		var checks []validation.Result
		if readErr == nil && closeErr == nil && len(data) <= maximumManifestSize && json.Unmarshal(data, &checks) == nil {
			return checks
		}
	}

	return nil
}
