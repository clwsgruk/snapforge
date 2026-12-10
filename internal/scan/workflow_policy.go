package scan

import (
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func inferWorkflowRole(path, name, event, displayTitle string) string {
	haystack := strings.ToLower(path + " " + name)

	title := strings.ToLower(displayTitle)
	if event == "issue_comment" && strings.Contains(title, "call for testing") && strings.Contains(title, "candidate") {
		return "release-to-candidate"
	}

	if strings.Contains(haystack, "promot") || strings.Contains(haystack, "stable") {
		return "promote-to-stable"
	}

	if strings.Contains(haystack, "release") || strings.Contains(haystack, "candidate") {
		return "release-to-candidate"
	}

	if strings.Contains(haystack, "sync-version") || strings.Contains(haystack, "update") || strings.Contains(haystack, "upstream") {
		return "update"
	}

	if strings.Contains(haystack, "pull") || strings.Contains(haystack, "pr") || event == "pull_request" {
		return "pull-request"
	}

	return "other"
}

func workflowFilenameDrift(workflows []observation.Workflow) []observation.Workflow {
	drift := make([]observation.Workflow, 0)

	for _, item := range workflows {
		expected := observation.CanonicalWorkflowPath(item.Path)
		if expected == "" || expected == item.Path {
			continue
		}

		item.ExpectedPath = expected
		if item.Role == "" {
			item.Role = inferWorkflowRole(item.Path, item.Name, "", "")
		}

		drift = append(drift, item)
	}

	slices.SortFunc(drift, func(left, right observation.Workflow) int {
		return strings.Compare(left.Repository+"\x00"+left.Role+"\x00"+left.Path, right.Repository+"\x00"+right.Role+"\x00"+right.Path)
	})

	return drift
}
