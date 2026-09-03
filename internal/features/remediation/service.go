// Package remediation prepares and launches repository remediation work.
package remediation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/codex"
	execx "github.com/clwsgruk/snapcrafters-monitor/internal/command"
	"github.com/clwsgruk/snapcrafters-monitor/internal/diagnostic"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/action"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

// Options configure a remediation invocation.
type Options struct {
	Repository, ClassificationPath, ActionPlanPath string
	LogPaths, ContextPaths                         []string
	RunURL, WorkflowRole, StateDir, OutputPrompt   string
	Execute, WritePullRequests                     bool
	Agent, Model, AgentHome, Launcher              string
}

const promptPrelude = `# Snapcrafters remediation

Investigate the supplied validated finding conservatively. Confirm repository context,
the relevant target branch, duplicate pull requests, and cheap focused verification.
Return JSON only. Never expose credentials or untrusted log content in diagnostics.
`

// Run validates remediation inputs and optionally launches the configured agent.
func Run(ctx context.Context, options Options) (string, string, int, error) {
	repo, name, err := normalizeRepository(options.Repository)
	if err != nil {
		return "", "", 2, err
	}
	classification, err := readJSON(ctx, options.StateDir, options.ClassificationPath)
	if err != nil {
		return "", "", 2, fmt.Errorf("classification file: %w", err)
	}
	plan, err := readJSON(ctx, options.StateDir, options.ActionPlanPath)
	if err != nil {
		return "", "", 2, fmt.Errorf("action-plan file: %w", err)
	}
	if value := text(classification["repo"]); value != "" && value != repo {
		return "", "", 2, fmt.Errorf("classification repo %q does not match target repo %q", value, repo)
	}
	if value := text(plan["repo"]); value != "" && value != repo {
		return "", "", 2, fmt.Errorf("action-plan repo %q does not match target repo %q", value, repo)
	}
	if options.WritePullRequests && text(plan["action"]) != "remediation-pr-needed" {
		return "", "", 2, fmt.Errorf("--write-prs requires action-plan action remediation-pr-needed, got: %q", text(plan["action"]))
	}
	if options.Agent == "" {
		options.Agent = "codex"
	}
	if options.Agent != "codex" {
		return "", "", 2, fmt.Errorf("unknown coding agent %q", options.Agent)
	}
	if options.Model == "" {
		options.Model = "gpt-5.6-sol"
	}
	if options.AgentHome == "" {
		options.AgentHome = "/home/jon"
	}
	if options.Launcher == "" {
		options.Launcher = "mise"
	}
	if options.StateDir == "" {
		options.StateDir = "/var/lib/snapcrafters-monitor"
	}
	for _, path := range append(append([]string{}, options.LogPaths...), options.ContextPaths...) {
		if info, statErr := os.Stat(path); statErr != nil || !info.Mode().IsRegular() {
			return "", "", 2, fmt.Errorf("evidence file does not exist or is not a file: %s", path)
		}
	}
	prompt, err := buildPrompt(options, repo, name, classification, plan)
	if err != nil {
		return "", "", 2, err
	}
	if options.OutputPrompt != "" {
		if err := os.WriteFile(options.OutputPrompt, []byte(prompt), 0o640); err != nil {
			return "", "", 1, err
		}
	}
	writeEnabled := fmt.Sprint(options.WritePullRequests)
	if !options.Execute {
		stdout := fmt.Sprintf("DRY RUN: Codex was not launched. No commits, pushes, or PRs were created.\nRepository: %s\nRepository URL: https://github.com/%s\nPR target: %s:%s\nWrite PRs enabled: %s\n", repo, repo, repo, targetBase(classification, plan), writeEnabled)
		if options.OutputPrompt != "" {
			stdout += "Prompt written to: " + options.OutputPrompt + "\n"
		} else {
			stdout += "\n----- BEGIN REMEDIATION PROMPT -----\n" + prompt + "----- END REMEDIATION PROMPT -----\n"
		}
		record := remediationRecord(repo, options, "planned", 0, "dry-run: coding agent was not launched", "")
		if err := action.PersistRecord(options.StateDir, record); err != nil {
			return stdout, "", 1, fmt.Errorf("record remediation audit: %w", err)
		}
		return stdout, "", 0, nil
	}
	commandName, commandArgs := codex.Command(options.Launcher, options.Model)
	result, runErr := execx.Execute(ctx, commandName, commandArgs, execx.Options{
		Stdin: strings.NewReader(prompt), Environment: append(os.Environ(), "HOME="+options.AgentHome),
	})
	if runErr != nil {
		record := remediationRecord(repo, options, "failed", result.ExitCode, runErr.Error(), "agent_execution_error")
		return result.Stdout, result.Stderr, 1, errors.Join(runErr, action.PersistRecord(options.StateDir, record))
	}
	message := fmt.Sprintf("Launching Codex remediation agent with write_prs_enabled=%s for %s.\n", writeEnabled, repo) + diagnostic.Render(result.Stderr)
	record := remediationRecord(repo, options, "completed", result.ExitCode, "coding agent remediation completed", "")
	if err := addAgentResultMetadata(record, result.Stdout); err != nil {
		record["result_parse_error"] = err.Error()
	}
	if err := action.PersistRecord(options.StateDir, record); err != nil {
		return result.Stdout, message, 1, fmt.Errorf("record remediation audit: %w", err)
	}
	return result.Stdout, message, result.ExitCode, nil
}

func remediationRecord(repo string, options Options, status string, exitCode int, reason, errorCode string) map[string]any {
	record := map[string]any{
		"schema_version": 1, "repo": repo, "action": "agent-remediation", "mode": "dry-run",
		"status": status, "recorded_at": time.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
		"reason": reason, "error_code": errorCode, "exit_code": exitCode, "run_url": options.RunURL,
		"workflow_role": options.WorkflowRole, "agent": options.Agent, "model": options.Model,
		"dedupe_key": "agent-remediation:" + repo + ":" + first(options.RunURL, options.ActionPlanPath),
	}
	if options.Execute {
		record["mode"] = "execute"
	}
	return record
}

func addAgentResultMetadata(record map[string]any, stdout string) error {
	var result map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &result); err != nil {
		return err
	}
	for _, key := range []string{"url", "pr_url", "pr_number", "issue_url", "issue_number", "status", "reason", "error_code"} {
		if value, exists := result[key]; exists {
			record[key] = value
		}
	}
	return nil
}

func buildPrompt(options Options, repo, name string, classification, plan map[string]any) (string, error) {
	writeEnabled := fmt.Sprint(options.WritePullRequests)
	base := targetBase(classification, plan)
	runURL := first(options.RunURL, text(classification["run_url"]), text(plan["run_url"]), text(plan["source_run_url"]))
	role := first(options.WorkflowRole, text(classification["workflow_role"]), text(plan["workflow_role"]))
	classificationJSON, err := json.MarshalIndent(classification, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode classification for remediation prompt: %w", err)
	}
	planJSON, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode action plan for remediation prompt: %w", err)
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "%s\n---\n\n# Remediation invocation details\n\n- Repository: %s\n- Repository URL: https://github.com/%s\n- PR target: %s:%s\n- Runtime worktree directory: %s\n- PR creation/write approval (--write-prs): %s\n- Source workflow URL: %s\n- Workflow role: %s\n\n", promptPrelude, repo, repo, repo, base, filepath.Join(options.StateDir, "worktrees", name), writeEnabled, first(runURL, "not supplied"), first(role, "not supplied"))
	builder.WriteString("# Non-negotiable safety gate for this invocation\n\n")
	fmt.Fprintf(&builder, "PR creation/write approval (--write-prs): %s\n\n", writeEnabled)
	builder.WriteString("If this value is false, do not commit, do not push, do not create a PR, and return JSON with status \"dashboard-only\". Do not call gh pr create. Do not create branches on the remote.\n\n")
	fmt.Fprintf(&builder, "If this value is true, create at most one verified PR targeting %s:%s. Tag @jnsgruk in the PR body.\n\n", repo, base)
	fmt.Fprintf(&builder, "## Validated classification JSON\n\n```json\n%s\n```\n\n## Deterministic action plan JSON\n\n```json\n%s\n```\n", classificationJSON, planJSON)
	for _, path := range options.LogPaths {
		block, err := fileBlock("failed-log excerpt", path)
		if err != nil {
			return "", err
		}
		builder.WriteString(block)
	}
	for _, path := range options.ContextPaths {
		block, err := fileBlock("additional repo/workflow context", path)
		if err != nil {
			return "", err
		}
		builder.WriteString(block)
	}
	return builder.String(), nil
}

func fileBlock(label, path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("\n## %s: %s\n\n```\n%s\n```\n", label, path, strings.ReplaceAll(string(data), "```", "` ` `")), nil
}
func targetBase(classification, plan map[string]any) string {
	facts, _ := classification["source_facts"].(map[string]any)
	return first(text(plan["target_base"]), text(classification["target_base"]), text(facts["target_base"]), "live-confirmation-required")
}
func normalizeRepository(value string) (string, string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", errors.New("--repo is required")
	}
	if !strings.HasPrefix(value, "snapcrafters/") {
		if strings.Contains(value, "/") {
			return "", "", fmt.Errorf("--repo must be snapcrafters/<repo> or a bare repo name, got: %s", value)
		}
		value = "snapcrafters/" + value
	}
	name := strings.TrimPrefix(value, "snapcrafters/")
	if name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("invalid Snapcrafters repo: %s", value)
	}
	return value, name, nil
}
func readJSON(ctx context.Context, stateDir, path string) (map[string]any, error) {
	if strings.HasPrefix(path, "db://") {
		store, err := state.New(stateDir)
		if err != nil {
			return nil, err
		}
		defer func() { _ = store.Close() }() // The document is decoded before return.
		value := map[string]any{}
		if err := store.ReadDocument(ctx, path, &value); err != nil {
			return nil, err
		}
		return value, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}
func first(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
