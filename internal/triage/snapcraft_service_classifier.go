package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type snapcraftServiceClassifier struct{}

func (snapcraftServiceClassifier) ID() string { return "snapcraft-service" }

func (snapcraftServiceClassifier) Family() string { return "snapcraft-remote-build" }

func (snapcraftServiceClassifier) Classify(_ context.Context, input Input) (Match, error) {
	return snapcraftErrorMatch(input, "ordinary", Match{
		Disposition: observation.Transient,
		Confidence:  0.95,
		Summary:     "Snapcraft reported a remote service failure.",
		Recovery:    RecoveryOrdinary,
	}), nil
}
