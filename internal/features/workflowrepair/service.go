// Package workflowrepair prepares and records workflow-filename repairs.
package workflowrepair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	execx "github.com/clwsgruk/snapcrafters-monitor/internal/command"
	"github.com/clwsgruk/snapcrafters-monitor/internal/diagnostic"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/action"
	"github.com/clwsgruk/snapcrafters-monitor/internal/workflow"
)

const (
	actionName       = "workflow-filename-pr"
	branchName       = "chore/workflow-filename-drift"
	commitMessage    = "chore: standardise workflow filenames [skip ci]"
	pullRequestTitle = "chore: standardise workflow filenames"
)

// Options configure a workflow-filename repair run.
type Options struct {
	StateDir, ObservationPath string
	WritePullRequests         bool
}

// Result summarizes workflow-filename repair records.
type Result struct {
	Observation string           `json:"observation"`
	Mode        string           `json:"mode"`
	Count       int              `json:"count"`
	Records     []map[string]any `json:"records"`
}

// Run validates drift observations and optionally opens repair pull requests.
func Run(ctx context.Context, options Options) (Result, error) {
	path := options.ObservationPath
	if path == "" {
		var err error
		path, err = latestObservation(options.StateDir)
		if err != nil {
			return Result{}, err
		}
	}
	if path == "" {
		return Result{}, fmt.Errorf("no observation JSON found under %s", filepath.Join(options.StateDir, "observations"))
	}
	observation, err := readObject(path)
	if err != nil {
		return Result{}, err
	}
	groups := Group(observation)
	repos := make([]string, 0, len(groups))
	for repo := range groups {
		repos = append(repos, repo)
	}
	sort.Strings(repos)
	result := Result{Observation: path, Mode: "dry-run", Records: []map[string]any{}}
	if options.WritePullRequests {
		result.Mode = "write-prs"
	}
	for _, repo := range repos {
		items := groups[repo]
		var record map[string]any
		if options.WritePullRequests {
			record, err = openPullRequest(ctx, repo, items, options.StateDir)
		} else {
			record = baseRecord(repo, items, "dry-run", "planned", "dry-run: PR write not attempted")
		}
		if err != nil {
			record = baseRecord(repo, items, "write-prs", "failed", err.Error())
			err = nil
		}
		if writeErr := action.PersistRecord(options.StateDir, record); writeErr != nil {
			return result, writeErr
		}
		result.Records = append(result.Records, record)
	}
	result.Count = len(result.Records)
	return result, nil
}

// Group returns valid filename drifts grouped by repository.
func Group(observation map[string]any) map[string][]map[string]any {
	result := map[string][]map[string]any{}
	items, _ := observation["workflow_filename_drift"].([]any)
	for _, value := range items {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		repo, path, expected := text(item["repo"]), text(item["path"]), text(item["expected_path"])
		canonical, known := workflow.CanonicalPath(path)
		if !strings.HasPrefix(repo, "snapcrafters/") || !known || expected != canonical {
			continue
		}
		result[repo] = append(result[repo], item)
	}
	for repo := range result {
		sort.Slice(result[repo], func(i, j int) bool { return text(result[repo][i]["path"]) < text(result[repo][j]["path"]) })
	}
	return result
}

func openPullRequest(ctx context.Context, repo string, items []map[string]any, stateDir string) (map[string]any, error) {
	key := dedupeKey(repo, items)
	priorSuccess, err := action.HasPriorSuccess(stateDir, key)
	if err != nil {
		return nil, fmt.Errorf("load action history: %w", err)
	}
	if priorSuccess {
		return baseRecord(repo, items, "write-prs", "skipped-duplicate", "dedupe key already succeeded"), nil
	}
	duplicate, err := duplicateURL(ctx, repo, items)
	if err != nil {
		return nil, err
	}
	if duplicate != "" {
		record := baseRecord(repo, items, "write-prs", "skipped-duplicate", "matching open PR already exists")
		record["url"] = duplicate
		return record, nil
	}
	metadata, err := commandJSON(ctx, "gh", "repo", "view", repo, "--json", "isArchived,defaultBranchRef,url")
	if err != nil {
		return nil, err
	}
	if archived, _ := metadata["isArchived"].(bool); archived {
		return baseRecord(repo, items, "write-prs", "blocked", "repository is archived/read-only"), nil
	}
	branch := "main"
	if ref, ok := metadata["defaultBranchRef"].(map[string]any); ok && text(ref["name"]) != "" {
		branch = text(ref["name"])
	}
	base := remediationBase(items, branch)
	worktree := filepath.Join(stateDir, "worktrees", "workflow-filename-drift", safe(strings.TrimPrefix(repo, "snapcrafters/")))
	if err := os.RemoveAll(worktree); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(worktree), 0o750); err != nil {
		return nil, err
	}
	if _, err := command(ctx, "", "gh", "repo", "clone", repo, worktree); err != nil {
		return nil, err
	}
	for _, args := range [][]string{{"fetch", "origin", base}, {"checkout", "-B", branchName, "origin/" + base}, {"config", "user.name", "clwsgruk"}, {"config", "user.email", "clwsgruk@agentmail.to"}} {
		if _, err := command(ctx, worktree, "git", args...); err != nil {
			return nil, err
		}
	}
	changed := []string{}
	for _, item := range items {
		current, expected := text(item["path"]), text(item["expected_path"])
		source, target := filepath.Join(worktree, filepath.FromSlash(current)), filepath.Join(worktree, filepath.FromSlash(expected))
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if _, err := os.Stat(target); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return nil, err
		}
		if _, err := command(ctx, worktree, "git", "mv", current, expected); err != nil {
			return nil, err
		}
		changed = append(changed, current+" -> "+expected)
	}
	readmeChanges, err := updateReadmes(worktree)
	if err != nil {
		return nil, err
	}
	changed = append(changed, readmeChanges...)
	if len(changed) == 0 {
		return baseRecord(repo, items, "write-prs", "skipped", "no legacy workflow files or README badge links were present on target branch"), nil
	}
	if _, err := command(ctx, worktree, "git", "diff", "--check"); err != nil {
		return nil, err
	}
	if _, err := command(ctx, worktree, "git", "commit", "-S", "-m", commitMessage); err != nil {
		return nil, err
	}
	commit, err := command(ctx, worktree, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if _, err := command(ctx, worktree, "git", "push", "-u", "origin", branchName); err != nil {
		return nil, err
	}
	body := pullRequestBody(base, changed)
	url, err := command(ctx, worktree, "gh", "pr", "create", "--repo", repo, "--base", base, "--head", branchName, "--title", pullRequestTitle, "--body", body)
	if err != nil {
		return nil, err
	}
	record := baseRecord(repo, items, "write-prs", "succeeded", "opened workflow filename remediation PR")
	record["url"], record["commit"], record["branch"], record["base"], record["changed_files"] = lastLine(url), strings.TrimSpace(commit), branchName, base, changed
	return record, nil
}

func duplicateURL(ctx context.Context, repo string, items []map[string]any) (string, error) {
	value, err := commandJSONList(ctx, "gh", "pr", "list", "--repo", repo, "--state", "open", "--json", "number,title,url,headRefName,body")
	if err != nil {
		return "", err
	}
	needles := []string{}
	for _, item := range items {
		needles = append(needles, strings.ToLower(text(item["path"])), strings.ToLower(text(item["expected_path"])))
	}
	for _, pr := range value {
		content := strings.ToLower(text(pr["title"]) + "\n" + text(pr["headRefName"]) + "\n" + text(pr["body"]))
		if strings.Contains(content, "workflow filename") || strings.Contains(content, "standardise workflow filenames") {
			return text(pr["url"]), nil
		}
		for _, needle := range needles {
			if needle != "" && strings.Contains(content, needle) {
				return text(pr["url"]), nil
			}
		}
	}
	return "", nil
}
func updateReadmes(root string) ([]string, error) {
	aliases := map[string]string{}
	for _, legacy := range []string{"pull-request.yaml", "test-snap-can-build.yml", "test-snap-can-build.yaml", "release-to-candidate.yaml", "promote-to-stable.yaml", "sync-version-with-upstream.yaml", "sync-upstream.yml", "sync-upstream.yaml", "sync-version.yml", "sync-version.yaml"} {
		canonical, _ := workflow.CanonicalPath(".github/workflows/" + legacy)
		aliases[legacy] = filepath.Base(canonical)
	}
	changed := []string{}
	for _, name := range []string{"README.md", "README.rst", "README"} {
		path := filepath.Join(root, name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		updated := string(data)
		for old, current := range aliases {
			updated = strings.ReplaceAll(updated, "/actions/workflows/"+old, "/actions/workflows/"+current)
		}
		if updated != string(data) {
			if err := os.WriteFile(path, []byte(updated), 0o640); err != nil {
				return nil, err
			}
			changed = append(changed, name)
		}
	}
	return changed, nil
}
func baseRecord(repo string, items []map[string]any, mode, status, message string) map[string]any {
	drift := []map[string]any{}
	for _, item := range items {
		drift = append(drift, map[string]any{"path": item["path"], "expected_path": item["expected_path"], "role": item["role"]})
	}
	return map[string]any{"schema_version": 1, "dedupe_key": dedupeKey(repo, items), "repo": repo, "action": actionName, "mode": mode, "status": status, "recorded_at": time.Now().UTC().Truncate(time.Second).Format(time.RFC3339), "message": message, "review_tag": "@jnsgruk", "drift": drift}
}
func dedupeKey(repo string, items []map[string]any) string {
	renames := []string{}
	for _, item := range items {
		renames = append(renames, text(item["path"])+"->"+text(item["expected_path"]))
	}
	return "workflow-filename-drift-pr:" + repo + ":" + strings.Join(renames, ",")
}
func remediationBase(items []map[string]any, fallback string) string {
	values := map[string]bool{}
	for _, item := range items {
		if base := strings.TrimSpace(text(item["target_base"])); base != "" {
			values[base] = true
		}
	}
	if len(values) == 1 {
		for value := range values {
			return value
		}
	}
	return fallback
}
func pullRequestBody(base string, changed []string) string {
	lines := []string{}
	for _, item := range changed {
		lines = append(lines, "- `"+item+"`")
	}
	return "## Summary\n- Standardises Snapcrafters workflow filenames on the canonical `.yml` paths.\n- Updates README workflow badges and links.\n\n## Changes\n" + strings.Join(lines, "\n") + "\n\n## Verification\n- `git diff --check`\n- Commit includes `[skip ci]`.\n- Target base: `" + base + "`\n\n@jnsgruk please review.\n"
}
func command(ctx context.Context, cwd, name string, args ...string) (string, error) {
	result, err := execx.Execute(ctx, name, args, execx.Options{Directory: cwd})
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", name, err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s exited %d: %s", name, result.ExitCode, diagnostic.Render(strings.TrimSpace(result.Stderr)))
	}
	return result.Stdout, nil
}
func commandJSON(ctx context.Context, name string, args ...string) (map[string]any, error) {
	stdout, err := command(ctx, "", name, args...)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(stdout), &value); err != nil {
		return nil, err
	}
	return value, nil
}
func commandJSONList(ctx context.Context, name string, args ...string) ([]map[string]any, error) {
	stdout, err := command(ctx, "", name, args...)
	if err != nil {
		return nil, err
	}
	var value []map[string]any
	if err := json.Unmarshal([]byte(stdout), &value); err != nil {
		return nil, err
	}
	return value, nil
}
func latestObservation(stateDir string) (string, error) {
	directory := filepath.Join(stateDir, "observations")
	entries, err := os.ReadDir(directory)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("read observations: %w", err)
	}
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "observation-") && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "", nil
	}
	return filepath.Join(directory, names[len(names)-1]), nil
}
func readObject(path string) (map[string]any, error) {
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
func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
func safe(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.-", r) {
			return r
		}
		return '-'
	}, value)
}
func lastLine(value string) string {
	lines := strings.Fields(value)
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}
