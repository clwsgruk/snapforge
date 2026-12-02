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
