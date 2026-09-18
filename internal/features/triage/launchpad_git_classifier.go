package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type launchpadGitClassifier struct{}

func (launchpadGitClassifier) ID() string { return "launchpad-git-unavailable" }

func (launchpadGitClassifier) Family() string { return "external-service" }

func (r launchpadGitClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		gitFailure := strings.Contains(lower, "fatal: unable to access 'http")
		launchpadHost := strings.Contains(lower, "git.launchpad.net")
		unavailable := strings.Contains(lower, "requested url returned error: 503")

		if gitFailure && launchpadHost && unavailable {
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
		Confidence:   1,
		Summary:      "Launchpad Git returned HTTP 503 during an external fetch.",
		Evidence:     evidence,
	}, nil
}
