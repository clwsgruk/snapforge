package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type pagesClassifier struct{}

func (pagesClassifier) ID() string { return "github-pages-unavailable" }

func (pagesClassifier) Family() string { return "github-pages" }

func (r pagesClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for index, line := range input.Lines {
		lower := strings.ToLower(line)
		if !pagesOperation(input, index) {
			continue
		}

		unavailable := strings.Contains(lower, "no server is currently available to service your request")
		http503 := strings.Contains(lower, "action failed with error unexpected http response: 503")
		if unavailable || http503 {
			evidence = appendUnique(evidence, line)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		ClassifierID: r.ID(),
		Matched:      true,
		Disposition:  harness.Transient,
		Confidence:   0.95,
		Summary:      "GitHub Pages reported service unavailability.",
		Evidence:     evidence,
		Recovery:     RecoveryOrdinary,
	}, nil
}

func pagesOperation(input Input, index int) bool {
	// GitHub's generated Pages workflow identity is exact. Custom workflows must
	// establish a deploy-pages operation in continuous job evidence.
	if input.WorkflowPath == "dynamic/pages/pages-build-deployment" {
		return true
	}

	for _, line := range input.Lines[operationStart(input, index) : index+1] {
		lower := diagnosticText(line)
		if strings.HasPrefix(lower, "##[group]run actions/deploy-pages@") || strings.HasPrefix(lower, "run actions/deploy-pages@") {
			return true
		}
	}

	return false
}
