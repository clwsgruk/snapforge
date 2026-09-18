package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type architectureClassifier struct{}

func (architectureClassifier) ID() string { return "snapcraft-architecture-conflict" }

func (architectureClassifier) Family() string { return "repository-configuration" }

func (r architectureClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "cannot use --build-on, architecture list is already set in snapcraft.yaml") {
			evidence = appendUnique(evidence, line)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		ClassifierID: r.ID(),
		Matched:      true,
		Disposition:  harness.NonTransient,
		Confidence:   1,
		Summary:      "The build-on argument conflicts with the Snapcraft architecture configuration.",
		Evidence:     evidence,
		Validation:   []string{"snapcraft-architecture"},
	}, nil
}
