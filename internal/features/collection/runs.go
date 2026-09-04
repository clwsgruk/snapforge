package collection

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/workflow"
)

var (
	failingConclusions = map[string]bool{"failure": true, "timed_out": true, "cancelled": true}
	activeStatuses     = map[string]bool{"queued": true, "requested": true, "waiting": true, "pending": true, "in_progress": true}
)

// WorkflowRole returns the policy role inferred for run.
func WorkflowRole(run snapshot.WorkflowRun) string {
	if run.Role != "" {
		return run.Role
	}
	return workflow.InferRole(run.Path, run.Name, run.Event, run.DisplayTitle)
}

// RunKind returns the identity kind and value used to group run history.
func RunKind(run snapshot.WorkflowRun) (string, string) {
	role := WorkflowRole(run)
	if run.Path != "" && (role == "release-to-candidate" || role == "pull-request") {
		return role, fmt.Sprintf("role:%s:path:%s", role, run.Path)
	}
	return role, "role:" + role
}

// FailedRunIdentity returns the stable inventory identity for a failed run.
func FailedRunIdentity(run snapshot.WorkflowRun) string {
	if run.Repository == "" {
		return ""
	}
	kind := run.WorkflowKind
	if kind == "" {
		_, kind = RunKind(run)
	}
	return fmt.Sprintf("failed-run:%s:%s", run.Repository, kind)
}

// RunsForExistingWorkflows removes runs whose workflows no longer exist.
func RunsForExistingWorkflows(runs []snapshot.WorkflowRun, workflows []snapshot.Workflow) []snapshot.WorkflowRun {
	ids := make(map[int64]bool)
	paths := make(map[string]bool)
	for _, workflow := range workflows {
		if workflow.ID != 0 {
			ids[workflow.ID] = true
		}
		if workflow.Path != "" {
			paths[workflow.Path] = true
		}
	}
	if len(ids) == 0 && len(paths) == 0 {
		return slices.Clone(runs)
	}
	current := make([]snapshot.WorkflowRun, 0, len(runs))
	for _, run := range runs {
		if ids[run.WorkflowID] || paths[run.Path] || (run.WorkflowID == 0 && run.Path == "") {
			current = append(current, run)
		}
	}
	return current
}

// RunsForOpenPullRequests removes pull-request runs without an open pull request.
func RunsForOpenPullRequests(runs []snapshot.WorkflowRun, pullRequests []snapshot.PullRequest, scanOK bool) []snapshot.WorkflowRun {
	if !scanOK {
		return slices.Clone(runs)
	}
	numbers := make(map[int]bool)
	heads := make(map[string]bool)
	shas := make(map[string]bool)
	for _, pullRequest := range pullRequests {
		numbers[pullRequest.Number] = true
		heads[pullRequest.Head] = true
		shas[pullRequest.HeadSHA] = true
	}
	current := make([]snapshot.WorkflowRun, 0, len(runs))
	for _, run := range runs {
		if run.Event != "pull_request" && WorkflowRole(run) != "pull-request" {
			current = append(current, run)
			continue
		}
		matched := false
		for _, pullRequest := range run.PullRequests {
			if numbers[pullRequest.Number] {
				matched = true
				break
			}
		}
		if matched || (run.HeadBranch != "" && heads[run.HeadBranch]) || (run.HeadSHA != "" && shas[run.HeadSHA]) {
			current = append(current, run)
		}
	}
	return current
}

// LatestFailingRunsByKind returns unresolved latest failures grouped by workflow kind.
func LatestFailingRunsByKind(runs []snapshot.WorkflowRun) []snapshot.WorkflowRun {
	groups := groupRuns(runs)
	selected := make([]snapshot.WorkflowRun, 0)
	for key, group := range groups {
		ordered := newestFirst(group)
		latestCompleted := -1
		for index, run := range ordered {
			if run.Conclusion != "" {
				latestCompleted = index
				break
			}
		}
		if latestCompleted < 0 || !failingConclusions[ordered[latestCompleted].Conclusion] {
			continue
		}
		streak, firstFailedAt := failureStreak(ordered)
		run := ordered[latestCompleted]
		run.Role = key.role
		run.WorkflowKind = key.kind
		run.FailureStreak = streak
		run.FirstFailedAt = firstFailedAt
		selected = append(selected, run)
	}
	sortRunsByIdentity(selected)
	return selected
}

// LatestInProgressRunsByKind returns latest active runs grouped by workflow kind.
func LatestInProgressRunsByKind(runs []snapshot.WorkflowRun) []snapshot.WorkflowRun {
	groups := groupRuns(runs)
	selected := make([]snapshot.WorkflowRun, 0)
	for key, group := range groups {
		latest := newestFirst(group)[0]
		if !activeStatuses[latest.Status] {
			continue
		}
		latest.Role = key.role
		latest.WorkflowKind = key.kind
		selected = append(selected, latest)
	}
	sortRunsByIdentity(selected)
	return selected
}

type runGroupKey struct{ role, kind string }

func groupRuns(runs []snapshot.WorkflowRun) map[runGroupKey][]snapshot.WorkflowRun {
	groups := make(map[runGroupKey][]snapshot.WorkflowRun)
	for _, run := range runs {
		role, kind := RunKind(run)
		key := runGroupKey{role: role, kind: kind}
		groups[key] = append(groups[key], run)
	}
	return groups
}

func newestFirst(runs []snapshot.WorkflowRun) []snapshot.WorkflowRun {
	ordered := slices.Clone(runs)
	slices.SortFunc(ordered, func(left, right snapshot.WorkflowRun) int {
		leftTime := githubTime(left.CreatedAt, left.UpdatedAt)
		rightTime := githubTime(right.CreatedAt, right.UpdatedAt)
		if compared := rightTime.Compare(leftTime); compared != 0 {
			return compared
		}
		if right.ID > left.ID {
			return 1
		}
		if right.ID < left.ID {
			return -1
		}
		return 0
	})
	return ordered
}

func githubTime(created, updated string) time.Time {
	value := created
	if value == "" {
		value = updated
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func failureStreak(ordered []snapshot.WorkflowRun) (int, string) {
	streak := 0
	firstFailedAt := ""
	for _, run := range ordered {
		if run.Conclusion == "" {
			continue
		}
		if !failingConclusions[run.Conclusion] {
			break
		}
		streak++
		firstFailedAt = run.CreatedAt
		if firstFailedAt == "" {
			firstFailedAt = run.UpdatedAt
		}
	}
	return streak, firstFailedAt
}

func sortRunsByIdentity(runs []snapshot.WorkflowRun) {
	slices.SortFunc(runs, func(left, right snapshot.WorkflowRun) int {
		return strings.Compare(left.Repository+"\x00"+left.Role+"\x00"+left.WorkflowKind, right.Repository+"\x00"+right.Role+"\x00"+right.WorkflowKind)
	})
}
