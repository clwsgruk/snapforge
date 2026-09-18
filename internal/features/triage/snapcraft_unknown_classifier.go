package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftUnknownClassifier struct{}

func (snapcraftUnknownClassifier) ID() string { return "snapcraft-internal-unknown" }

func (snapcraftUnknownClassifier) Family() string { return "snapcraft-remote-build" }

func (r snapcraftUnknownClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := diagnosticText(line)
		if !strings.HasPrefix(lower, "snapcraft internal error:") || snapcraftErrorKind(lower) != "unknown" {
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
		Disposition:  harness.Unknown,
		Confidence:   0.55,
		Summary:      "Unrecognized Snapcraft internal error requires root-cause analysis.",
		Evidence:     evidence,
		Recovery:     RecoveryOrdinary,
	}, nil
}
