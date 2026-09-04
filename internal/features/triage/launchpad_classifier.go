package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type launchpadClassifier struct{}

func (launchpadClassifier) ID() string { return "launchpad-unavailable" }

func (launchpadClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	joined := strings.ToLower(strings.Join(input.Lines, "\n"))
	if !strings.Contains(joined, "git.launchpad.net") || !strings.Contains(joined, "requested url returned error: 503") {
		return Signal{}, nil
	}
	return Signal{
		ClassifierID: "launchpad-unavailable", Matched: true, Disposition: harness.Transient, Confidence: 1,
		Summary:  "Launchpad returned HTTP 503 before repository build logic ran.",
		Evidence: matchingLines(input.Lines, "git.launchpad.net", "requested url returned error: 503"), Authoritative: true,
	}, nil
}
