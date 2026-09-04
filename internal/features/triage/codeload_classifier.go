package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type codeloadClassifier struct{}

func (codeloadClassifier) ID() string { return "codeload-download" }

func (codeloadClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	joined := strings.ToLower(strings.Join(input.Lines, "\n"))
	if !strings.Contains(joined, "codeload.github.com") || !strings.Contains(joined, "failed to download archive") {
		return Signal{}, nil
	}
	return Signal{
		ClassifierID: "codeload-download", Matched: true, Disposition: harness.Transient, Confidence: 1,
		Summary:  "GitHub failed while downloading a workflow action archive before repository logic ran.",
		Evidence: matchingLines(input.Lines, "codeload.github.com", "failed to download archive"), Authoritative: true,
	}, nil
}
