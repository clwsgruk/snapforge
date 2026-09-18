package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftBadRequestClassifier struct{}

func (snapcraftBadRequestClassifier) ID() string { return "snapcraft-bad-request" }

func (snapcraftBadRequestClassifier) Family() string { return "snapcraft-remote-build" }

func (r snapcraftBadRequestClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := diagnosticText(line)
		if !strings.HasPrefix(lower, "snapcraft internal error:") || snapcraftErrorKind(lower) != "badrequest" {
			continue
		}

		evidence = appendUnique(evidence, line)
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		ClassifierID: r.ID(),
		Matched:      true,
		Disposition:  harness.Transient,
		Confidence:   0.95,
		Summary:      "Snapcraft reported a remote service failure.",
		Evidence:     evidence,
		Recovery:     RecoverySnapcraftBadRequest,
	}, nil
}
