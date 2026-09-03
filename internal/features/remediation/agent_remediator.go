package remediation

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

// AgentRemediator delegates non-transient findings to a configured agent profile.
type AgentRemediator struct {
	Runner        agent.Runner
	Profile       agent.Profile
	WorkspaceRoot string
	OutputRoot    string
}

// ID returns the stable registry identity.
func (AgentRemediator) ID() string { return "agent" }

// Matches reports whether the authoritative classification is eligible for automatic remediation.
func (AgentRemediator) Matches(input Input) bool {
	return input.Classification.Authoritative && input.Classification.Disposition == harness.NonTransient && input.Classification.Confidence >= 0.80
}

// Remediate runs the selected profile and returns its local patch and log paths.
func (r AgentRemediator) Remediate(ctx context.Context, input Input) (Result, error) {
	if r.Runner == nil {
		return Result{}, errors.New("agent runner is required")
	}
	executionID := input.ExecutionID
	if executionID == "" {
		executionID = input.Classification.ID
	}
	workspace := filepath.Join(r.WorkspaceRoot, executionID)
	output := filepath.Join(r.OutputRoot, executionID)
	if err := os.MkdirAll(workspace, 0o770); err != nil {
		return Result{}, err
	}
	if err := os.Chmod(workspace, 0o770); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(output, 0o770); err != nil {
		return Result{}, err
	}
	if err := os.Chmod(output, 0o770); err != nil {
		return Result{}, err
	}
	result, err := r.Runner.Run(ctx, r.Profile, agent.Task{
		ExecutionID: executionID, Purpose: agent.Remediate, Repository: input.Finding.Repository,
		RepositoryRef: workspace, BaseSHA: input.BaseSHA, ContextRef: input.ContextRef, Guidance: input.Guidance,
		Context:        append([]string{input.Finding.Summary, input.Classification.Summary}, input.Classification.Evidence...),
		OutputContract: "maintenance-agent-result-v1",
	}, workspace, output)
	if err != nil {
		return Result{}, err
	}
	return Result{RemediatorID: r.ID(), Summary: result.Summary, Workspace: workspace, OutputDirectory: output,
		PatchPath: result.PatchPath, LogPath: result.LogPath, Verification: result.Verification}, nil
}
