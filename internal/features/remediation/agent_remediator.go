package remediation

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/harness"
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
	result, err := r.Runner.Run(ctx, agent.RunInput{
		Profile: r.Profile,
		Task: agent.Task{
			ExecutionID: executionID, Purpose: agent.Remediate, Repository: input.Finding.Repository,
			RepositoryRef: workspace, BaseSHA: input.BaseSHA, ContextRef: input.ContextRef, Guidance: input.Guidance,
			Context: append([]string{
				input.Finding.Summary, input.Classification.Summary,
				"Write the result summary as a concise pull request description for a human reviewer: briefly explain the issue, the root cause, and what the patch changes (including secondary changes). Link to the failing CI run or issue when available. For dependency regressions, investigate upstream source history and link the specific commit or source change that introduced the failing code; a downstream version-bump commit or release link alone is insufficient. Explain how that change interacts with this build configuration to cause the failure. If the introducing change cannot be established, say so and link the verified upstream source or issue instead. Reference other verified external changes where relevant. Distinguish confirmed causes from hypotheses; do not invent links or claim an upstream regression without evidence. Keep it concise, but include enough causal detail for a reviewer to assess the repair; use up to three short paragraphs or a short paragraph and a few bullets. Omit internal finding IDs, patch and validation hashes, staging details, agent process, and validation results; Snapforge adds those separately as metadata.",
				input.Finding.SourceURL,
			}, input.Classification.Evidence...),
			OutputContract: "maintenance-agent-result-v1",
		},
		Workspace: workspace, OutputDirectory: output,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{
		RemediatorID: r.ID(), Summary: result.Summary, Workspace: workspace, OutputDirectory: output,
		PatchPath: result.PatchPath, LogPath: result.LogPath, Verification: result.Verification,
	}, nil
}
