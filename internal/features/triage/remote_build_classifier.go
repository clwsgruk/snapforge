package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type remoteBuildClassifier struct{}

func (remoteBuildClassifier) ID() string { return "remote-build-artifact" }

func (remoteBuildClassifier) Family() string { return "diagnostic-symptom" }

func (remoteBuildClassifier) Classify(_ context.Context, input Input) (Match, error) {
	joined := strings.ToLower(strings.Join(diagnosticLines(input), "\n"))
	timedOut := strings.Contains(joined, "timed out waiting for build")
	missing := strings.Contains(joined, ".snap") && (strings.Contains(joined, "does not exist") || strings.Contains(joined, "no snap artifact"))
	if !timedOut && !missing {
		return Match{}, nil
	}

	return Match{
		ClassifierID: "remote-build-artifact",
		Matched:      true,
		Disposition:  harness.Unknown,
		Confidence:   0.40,
		Summary:      "Missing output or a remote-build timeout does not establish the root cause; inspect preceding build diagnostics.",
		Evidence:     matchingLines(diagnosticLines(input), "timed out waiting for build", ".snap", "no snap artifact"),
	}, nil
}
