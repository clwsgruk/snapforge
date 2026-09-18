package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type retiredActionClassifier struct{}

func (retiredActionClassifier) ID() string { return "retired-upload-artifact" }

func (retiredActionClassifier) Family() string { return "repository-configuration" }

func (r retiredActionClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		quoted := strings.Contains(lower, "deprecated version of `actions/upload-artifact: v3`")
		unquoted := strings.Contains(lower, "deprecated version of actions/upload-artifact: v3")
		if quoted || unquoted {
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
		Summary:      "The workflow references retired upload-artifact v3; update it with workflow validation.",
		Evidence:     evidence,
		Validation:   []string{"github-workflow"},
	}, nil
}
