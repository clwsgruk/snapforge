package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type remoteBuildClassifier struct{}

func (remoteBuildClassifier) ID() string { return "remote-build-artifact" }

func (remoteBuildClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	joined := strings.ToLower(strings.Join(input.Lines, "\n"))
	timedOut := strings.Contains(joined, "timed out waiting for build")
	missing := strings.Contains(joined, ".snap") && (strings.Contains(joined, "does not exist") || strings.Contains(joined, "no snap artifact"))
	if !timedOut && !missing {
		return Signal{}, nil
	}
	return Signal{
		ClassifierID: "remote-build-artifact", Matched: true, Disposition: harness.Unknown, Confidence: 0.40,
		Summary:  "Missing output or a remote-build timeout does not establish the root cause; inspect preceding build diagnostics.",
		Evidence: matchingLines(input.Lines, "timed out waiting for build", ".snap", "no snap artifact"),
	}, nil
}
