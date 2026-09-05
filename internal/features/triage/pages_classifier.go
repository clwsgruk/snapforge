package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type pagesClassifier struct{}

func (pagesClassifier) ID() string { return "github-pages" }

func (pagesClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	joined := strings.ToLower(strings.Join(input.Lines, "\n"))
	pages := strings.Contains(joined, "actions/deploy-pages@") || strings.Contains(joined, "github-pages") || strings.Contains(strings.ToLower(input.WorkflowPath), "pages")
	if !pages {
		return Signal{}, nil
	}
	for _, line := range input.Lines {
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "no server is currently available to service your request"),
			strings.Contains(lower, "action failed with error unexpected http response: 503"):
			return Signal{
				ClassifierID: "github-pages", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
				Summary: "GitHub Pages reported service unavailability; retry the deployment without a snap-source patch.", Evidence: []string{line}, Authoritative: true,
			}, nil
		case strings.Contains(lower, "due to in progress deployment"), strings.Contains(lower, "deployment failed, try again later"):
			return Signal{
				ClassifierID: "github-pages", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
				Summary: "Recheck GitHub Pages deployment state before recovery; do not patch source or cancel an existing deployment.", Evidence: []string{line}, Authoritative: true, Recovery: "pages-state",
			}, nil
		}
	}
	return Signal{}, nil
}
