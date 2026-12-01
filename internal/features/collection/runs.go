package collection

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	failingConclusions = map[string]bool{"failure": true, "timed_out": true, "cancelled": true}
	activeStatuses     = map[string]bool{"queued": true, "requested": true, "waiting": true, "pending": true, "in_progress": true}
)

func workflowRole(run observation.WorkflowRun) string {
	if run.Role != "" {
		return run.Role
	}

	return inferWorkflowRole(run.Path, run.Name, run.Event, run.DisplayTitle)
}

func runKind(run observation.WorkflowRun) (string, string) {
	role := workflowRole(run)
	if run.Path != "" && (role == "release-to-candidate" || role == "pull-request") {
		return role, fmt.Sprintf("role:%s:path:%s", role, run.Path)
	}

	return role, "role:" + role
}

func runsForExistingWorkflows(runs []observation.WorkflowRun, workflows []observation.Workflow) []observation.WorkflowRun {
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

	current := make([]observation.WorkflowRun, 0, len(runs))
	for _, run := range runs {
		if ids[run.WorkflowID] || paths[run.Path] || (run.WorkflowID == 0 && run.Path == "") {
			current = append(current, run)
		}
	}

	return current
}

func runsForOpenPullRequests(runs []observation.WorkflowRun, pullRequests []observation.PullRequest, scanOK bool) []observation.WorkflowRun {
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

	current := make([]observation.WorkflowRun, 0, len(runs))
	for _, run := range runs {
		if run.Event != "pull_request" && workflowRole(run) != "pull-request" {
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

func latestFailingRunsByKind(runs []observation.WorkflowRun) []observation.WorkflowRun {
	groups := groupRuns(runs)
	selected := make([]observation.WorkflowRun, 0)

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

		if ordered[latestCompleted].Conclusion == "cancelled" && hasNewerActiveRun(ordered[:latestCompleted]) {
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

func hasNewerActiveRun(runs []observation.WorkflowRun) bool {
	return slices.ContainsFunc(runs, func(run observation.WorkflowRun) bool {
		return activeStatuses[run.Status]
	})
}

func latestInProgressRunsByKind(runs []observation.WorkflowRun) []observation.WorkflowRun {
	groups := groupRuns(runs)
	selected := make([]observation.WorkflowRun, 0)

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

func groupRuns(runs []observation.WorkflowRun) map[runGroupKey][]observation.WorkflowRun {
	groups := make(map[runGroupKey][]observation.WorkflowRun)

	for _, run := range runs {
		role, kind := runKind(run)
		key := runGroupKey{role: role, kind: kind}
		groups[key] = append(groups[key], run)
	}

	return groups
}

func newestFirst(runs []observation.WorkflowRun) []observation.WorkflowRun {
	ordered := slices.Clone(runs)
	slices.SortFunc(ordered, func(left, right observation.WorkflowRun) int {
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

func failureStreak(ordered []observation.WorkflowRun) (int, string) {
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

func sortRunsByIdentity(runs []observation.WorkflowRun) {
	slices.SortFunc(runs, func(left, right observation.WorkflowRun) int {
		return strings.Compare(left.Repository+"\x00"+left.Role+"\x00"+left.WorkflowKind, right.Repository+"\x00"+right.Role+"\x00"+right.WorkflowKind)
	})
}
