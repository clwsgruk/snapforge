package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type configurationClassifier struct{}

func (configurationClassifier) ID() string { return "configuration-blocked" }

func (configurationClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	for _, line := range input.Lines {
		lower := strings.ToLower(line)
		summary := ""
		if strings.Contains(lower, "lxd requires additional permissions") ||
			(strings.Contains(lower, "lxd unix socket") && strings.Contains(lower, "not accessible: permission denied")) {
			summary = "The runner cannot access LXD. Check the runner user's LXD group/socket permissions and initialization; a source patch or repeated rerun will not grant access."
		}
		if strings.Contains(lower, "the requested model is not supported") &&
			(strings.Contains(strings.ToLower(input.JobName+" "+input.WorkflowPath), "copilot") || strings.Contains(lower, "copilot")) {
			summary = "The Copilot integration rejected its configured model. Select a supported model in that integration's configuration before rerunning; do not modify the snap."
		}
		if summary != "" {
			return Signal{ClassifierID: "configuration-blocked", Matched: true, Disposition: harness.Blocked, Confidence: 1, Summary: summary, Evidence: []string{line}, Authoritative: true}, nil
		}
	}
	return Signal{}, nil
}
