package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type codeloadClassifier struct{}

func (codeloadClassifier) ID() string { return "codeload-download" }

func (codeloadClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	matched := false
	for _, line := range input.Lines {
		lower := strings.ToLower(line)
		matched = matched || (strings.Contains(lower, "codeload.github.com") && strings.Contains(lower, "failed to download archive"))
	}
	if !matched {
		return Signal{}, nil
	}
	return Signal{
		ClassifierID: "codeload-download", Matched: true, Disposition: harness.Transient, Confidence: 1,
		Summary:  "GitHub failed while downloading a workflow action archive before repository logic ran.",
		Evidence: matchingLines(input.Lines, "codeload.github.com", "failed to download archive"), Authoritative: true,
	}, nil
}
