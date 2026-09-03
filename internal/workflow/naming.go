// Package workflow defines canonical workflow naming and role policy.
package workflow

import (
	"slices"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

var standardPaths = map[string]string{
	"pull-request":         ".github/workflows/pull-request.yml",
	"release-to-candidate": ".github/workflows/release-to-candidate.yml",
	"promote-to-stable":    ".github/workflows/promote-to-stable.yml",
	"update":               ".github/workflows/sync-version-with-upstream.yml",
}

var filenameAliases = map[string]string{
	".github/workflows/pull-request.yaml":               standardPaths["pull-request"],
	".github/workflows/test-snap-can-build.yml":         standardPaths["pull-request"],
	".github/workflows/test-snap-can-build.yaml":        standardPaths["pull-request"],
	".github/workflows/release-to-candidate.yaml":       standardPaths["release-to-candidate"],
	".github/workflows/promote-to-stable.yaml":          standardPaths["promote-to-stable"],
	".github/workflows/sync-version-with-upstream.yaml": standardPaths["update"],
	".github/workflows/sync-upstream.yml":               standardPaths["update"],
	".github/workflows/sync-upstream.yaml":              standardPaths["update"],
	".github/workflows/sync-version.yml":                standardPaths["update"],
	".github/workflows/sync-version.yaml":               standardPaths["update"],
}

// CanonicalPath returns the canonical path for a recognized legacy path.
func CanonicalPath(path string) (string, bool) {
	expected, ok := filenameAliases[path]
	return expected, ok
}

// InferRole derives a monitor workflow role from GitHub workflow metadata.
func InferRole(path, name, event, displayTitle string) string {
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

// EligibleRerunRole reports whether policy permits automated reruns for role.
func EligibleRerunRole(role string) bool {
	return role == "update" || role == "release-to-candidate" || role == "promote-to-stable"
}

// FilenameDrift returns workflows whose recognized legacy paths need repair.
func FilenameDrift(workflows []snapshot.Workflow) []snapshot.Workflow {
	drift := make([]snapshot.Workflow, 0)
	for _, item := range workflows {
		expected := filenameAliases[item.Path]
		if expected == "" || expected == item.Path {
			continue
		}
		item.ExpectedPath = expected
		if item.Role == "" {
			item.Role = InferRole(item.Path, item.Name, "", "")
		}
		drift = append(drift, item)
	}
	slices.SortFunc(drift, func(left, right snapshot.Workflow) int {
		return strings.Compare(left.Repository+"\x00"+left.Role+"\x00"+left.Path, right.Repository+"\x00"+right.Role+"\x00"+right.Path)
	})
	return drift
}
