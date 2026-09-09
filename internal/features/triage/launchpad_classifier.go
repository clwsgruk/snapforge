package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type launchpadClassifier struct{}

func (launchpadClassifier) ID() string { return "launchpad-unavailable" }

func (launchpadClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	gitUnavailable := false
	archiveUnavailable := false
	for _, line := range input.Lines {
		lower := strings.ToLower(line)
		gitUnavailable = gitUnavailable || (strings.Contains(lower, "git.launchpad.net") && strings.Contains(lower, "requested url returned error: 503"))
		archiveUnavailable = archiveUnavailable || (strings.Contains(lower, "e: failed to fetch http://ftpmaster.internal/ubuntu/") &&
			(strings.Contains(lower, "could not connect to ftpmaster.internal:") || strings.Contains(lower, "unable to connect to ftpmaster.internal:")))
	}
	if !gitUnavailable && !archiveUnavailable {
		return Signal{}, nil
	}
	summary := "Launchpad returned HTTP 503 before repository build logic ran."
	evidence := matchingLines(input.Lines, "git.launchpad.net", "requested url returned error: 503")
	if archiveUnavailable {
		summary = "Launchpad's internal Ubuntu archive was unreachable during the remote build; retry without changing repository source."
		evidence = matchingLines(input.Lines, "e: failed to fetch http://ftpmaster.internal/ubuntu/")
	}
	return Signal{
		ClassifierID: "launchpad-unavailable", Matched: true, Disposition: harness.Transient, Confidence: 1,
		Summary: summary, Evidence: evidence, Authoritative: true,
	}, nil
}
