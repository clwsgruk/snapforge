package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftUnknownClassifier struct{}

func (snapcraftUnknownClassifier) ID() string { return "snapcraft-internal-unknown" }

func (snapcraftUnknownClassifier) Family() string { return "snapcraft-remote-build" }

func (snapcraftUnknownClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := snapcraftErrorEvidence(input, "unknown")

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: harness.Unknown,
		Confidence:  0.55,
		Summary:     "Unrecognized Snapcraft internal error requires root-cause analysis.",
		Evidence:    evidence,
		Recovery:    RecoveryOrdinary,
	}, nil
}
