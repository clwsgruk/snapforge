package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftUnknownClassifier struct{}

func (snapcraftUnknownClassifier) ID() string { return "snapcraft-internal-unknown" }

func (snapcraftUnknownClassifier) Family() string { return "snapcraft-remote-build" }

func (snapcraftUnknownClassifier) Classify(_ context.Context, input Input) (Match, error) {
	return snapcraftErrorMatch(input, "unknown", Match{
		Disposition: harness.Unknown,
		Confidence:  0.55,
		Summary:     "Unrecognized Snapcraft internal error requires root-cause analysis.",
		Recovery:    RecoveryOrdinary,
	}), nil
}
