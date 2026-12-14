package repair

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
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

// ID returns the stable registry identity.
func (AgentRemediator) ID() string { return "agent" }

// Matches reports whether the authoritative classification is eligible for automatic remediation.
func (AgentRemediator) Matches(input Input) bool {
	return input.Classification.Authoritative && input.Classification.Disposition == observation.NonTransient && input.Classification.Confidence >= 0.80
}

// Remediate runs the selected profile and returns its local patch and log paths.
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
				"For a source change, return pr_title as a Conventional Commit subject: <type>(optional-scope): <imperative summary>. The title must summarize the actual repair or the main purpose of the PR; do not use the failed workflow name, finding summary, or validator category as the title. Limit PR titles, commit subjects, and every commit body line to 99 columns. Wrap prose at word boundaries, preserve paragraphs, and keep URLs and identifiers intact; shorten the wording rather than exceeding the limit. Return commits as an ordered array of {subject, body, paths}, with a Conventional Commit subject and a separate description explaining what changed and why for each logical change. Keep the primary repair and unrelated drive-by fixes (including workflow issues caught by actionlint) in separate commits. Assign every changed file exactly once using exact repository-relative paths; keep changes to the same file together. Do not run git commit; the authenticated harness creates these commits from the validated patch.",
				"For a source change, write issue_summary and summary for the reviewer. In issue_summary, explain what failed and why. In summary, describe the fix, why it works and any secondary changes. Snapforge links the original failure separately. Use full public HTTPS URLs for upstream references. For dependency regressions, investigate upstream source history and link the specific commit or source change that introduced the failing code; a downstream version-bump commit or release link alone is insufficient. Explain how that change interacts with this build configuration to cause the failure. If the introducing change cannot be established, say so and link the verified upstream source or issue instead. Reference other verified external changes where relevant. Distinguish confirmed causes from hypotheses; do not invent links or claim an upstream regression without evidence. Keep it concise, but include enough causal detail for a reviewer to assess the repair; use up to three short paragraphs of plain prose, without headings or mentions. Omit internal finding IDs, patch and validation hashes, staging details, agent process, and validation results.",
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
		RemediatorID: r.ID(), Summary: result.Summary, Workspace: workspace, OutputDirectory: output,
		IssueSummary: result.IssueSummary, PRTitle: result.PRTitle, HowToTest: result.HowToTest, Commits: result.Commits, Status: result.Status,
		PatchPath: result.PatchPath, LogPath: result.LogPath, Verification: result.Verification,
		Model: result.Model, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens, RunnerSeconds: result.RunnerSeconds,
	}, nil
}
