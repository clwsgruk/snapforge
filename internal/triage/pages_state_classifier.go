package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type pagesStateClassifier struct{}

func (pagesStateClassifier) ID() string { return "github-pages-state" }

func (pagesStateClassifier) Family() string { return "github-pages" }

func (pagesStateClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for index, line := range input.Lines {
		lower := strings.ToLower(line)

		if !pagesOperation(input, index) {
			continue
		}

		if strings.Contains(lower, "due to in progress deployment") || strings.Contains(lower, "deployment failed, try again later") {
			evidence = appendUnique(evidence, line)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: observation.Transient,
		Confidence:  0.95,
		Summary:     "Recheck GitHub Pages deployment state before recovery.",
		Evidence:    evidence,
		Recovery:    RecoveryPagesState,
	}, nil
}
