package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type desktopClassifier struct{}

func (desktopClassifier) ID() string { return "desktop-duplicate-mimetype" }

func (desktopClassifier) Family() string { return "repository-configuration" }

func (desktopClassifier) Classify(_ context.Context, input Input) (Match, error) {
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
		Matched:     true,
		Disposition: observation.NonTransient,
		Confidence:  1,
		Summary:     "A desktop entry contains a duplicate MimeType key; validate desktop entries and build the snap.",
		Evidence:    evidence,
		Validation:  []string{"desktop-entry"},
	}, nil
}
