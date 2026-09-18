package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type desktopClassifier struct{}

func (desktopClassifier) ID() string { return "desktop-duplicate-mimetype" }

func (desktopClassifier) Family() string { return "repository-configuration" }

func (r desktopClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "option 'mimetype'") && strings.Contains(lower, "already exists") {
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
		Summary:      "A desktop entry contains a duplicate MimeType key; validate desktop entries and build the snap.",
		Evidence:     evidence,
		Validation:   []string{"desktop-entry"},
	}, nil
}
