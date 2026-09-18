package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type codeloadClassifier struct{}

func (codeloadClassifier) ID() string { return "codeload-download" }

func (codeloadClassifier) Family() string { return "external-service" }

func (codeloadClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "codeload.github.com") && strings.Contains(lower, "failed to download archive") {
			evidence = appendUnique(evidence, line)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		ClassifierID: "codeload-download",
		Matched:      true,
		Disposition:  harness.Transient,
		Confidence:   1,
		Summary:      "GitHub failed while downloading a workflow action archive before repository logic ran.",
		Evidence:     evidence,
	}, nil
}
