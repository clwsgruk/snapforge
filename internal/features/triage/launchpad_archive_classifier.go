package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type launchpadArchiveClassifier struct{}

func (launchpadArchiveClassifier) ID() string { return "launchpad-archive-unavailable" }

func (launchpadArchiveClassifier) Family() string { return "external-service" }

func (r launchpadArchiveClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		archiveFetch := strings.Contains(lower, "e: failed to fetch http://ftpmaster.internal/ubuntu/")
		connectionFailure := strings.Contains(lower, "could not connect to ftpmaster.internal:") ||
			strings.Contains(lower, "unable to connect to ftpmaster.internal:")
		if archiveFetch && connectionFailure {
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
		Summary:      "The Launchpad Ubuntu archive was unreachable during the remote build.",
		Evidence:     evidence,
	}, nil
}
