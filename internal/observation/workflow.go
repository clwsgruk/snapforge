package observation

import "strconv"

// WorkflowInactivity identifies a workflow disabled automatically by GitHub.
const WorkflowInactivity = "workflow-inactivity"

// InactivityFingerprint binds an inactivity finding to an immutable workflow ID.
func (w Workflow) InactivityFingerprint() string {
	if w.State != "disabled_inactivity" || w.ID <= 0 {
		return ""
	}

	return WorkflowInactivity + ":" + strconv.FormatInt(w.ID, 10)
}

// VersionSyncWorkflowPath identifies the canonical upstream version-sync workflow.
const VersionSyncWorkflowPath = ".github/workflows/sync-version-with-upstream.yml"

// CanonicalWorkflowPath returns a recognized workflow's standard filename,
// or the empty string for an unrecognized path.
func CanonicalWorkflowPath(path string) string {
	switch path {
	case ".github/workflows/pull-request.yml", ".github/workflows/pull-request.yaml",
		".github/workflows/test-snap-can-build.yml", ".github/workflows/test-snap-can-build.yaml":
		return ".github/workflows/pull-request.yml"
	case ".github/workflows/release-to-candidate.yml", ".github/workflows/release-to-candidate.yaml":
		return ".github/workflows/release-to-candidate.yml"
	case ".github/workflows/promote-to-stable.yml", ".github/workflows/promote-to-stable.yaml":
		return ".github/workflows/promote-to-stable.yml"
	case VersionSyncWorkflowPath, ".github/workflows/sync-version-with-upstream.yaml",
		".github/workflows/sync-upstream.yml", ".github/workflows/sync-upstream.yaml",
		".github/workflows/sync-version.yml", ".github/workflows/sync-version.yaml":
		return VersionSyncWorkflowPath
	default:
		return ""
	}
}
