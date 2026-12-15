package repair

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/agent"
)

var (
	errMissingAgentRunner = errors.New("agent runner is required")
	errInvalidPRTitle     = errors.New("agent PR title must be a Conventional Commit subject of at most 99 columns")
)

// AgentRemediator delegates non-transient findings to a configured agent profile.
type AgentRemediator struct {
	Runner        agent.Runner
	Profile       agent.Profile
	WorkspaceRoot string
	OutputRoot    string
}

// Remediate runs the selected profile and returns its local patch and publication plan.
func (r AgentRemediator) Remediate(ctx context.Context, input Input) (Result, error) {
	if r.Runner == nil {
		return Result{}, errMissingAgentRunner
	}

	executionID := input.ExecutionID
	if executionID == "" {
		executionID = input.Classification.ID
	}

	workspace := filepath.Join(r.WorkspaceRoot, executionID)
	output := filepath.Join(r.OutputRoot, executionID)

	var feedback *agent.Feedback
	if input.PreviousPatchPath != "" || len(input.ValidatorDiagnostics) > 0 {
		feedback = &agent.Feedback{PatchPath: input.PreviousPatchPath, Diagnostics: input.ValidatorDiagnostics}
	}

	result, err := r.Runner.Run(ctx, agent.RunInput{
		Profile: r.Profile,
		Task: agent.Task{
			ExecutionID: executionID, Purpose: agent.Remediate, Repository: input.Finding.Repository,
			RepositoryRef: workspace, BaseSHA: input.BaseSHA, FailedHeadSHA: input.FailedHeadSHA, ContextRef: input.ContextRef, Guidance: input.Guidance,
			Feedback: feedback,
			Context: append([]string{
				input.Finding.Summary, input.Classification.Summary,
				input.Finding.SourceURL,
			}, input.Classification.Evidence...),
			OutputContract: agent.MaintenanceResultContract,
		},
		Workspace: workspace, OutputDirectory: output, EvidenceName: fmt.Sprintf("round-%d", input.Iteration), Iteration: input.Iteration,
	})
	if err != nil {
		return Result{}, err
	}

	if result.Status != agent.ResultNoChange && result.PRTitle != "" && !conventionalSubject(result.PRTitle) {
		return Result{}, errInvalidPRTitle
	}

	return Result{
		Summary: result.Summary, Workspace: workspace, OutputDirectory: output,
		IssueSummary: result.IssueSummary, PRTitle: result.PRTitle, HowToTest: result.HowToTest, Commits: result.Commits, Status: result.Status,
		PatchPath: result.PatchPath,
		Model:     result.Model, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens, RunnerSeconds: result.RunnerSeconds,
	}, nil
}
