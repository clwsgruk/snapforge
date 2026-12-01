package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type snapcraftBadRequestClassifier struct{}

func (snapcraftBadRequestClassifier) ID() string { return "snapcraft-bad-request" }

func (snapcraftBadRequestClassifier) Family() string { return "snapcraft-remote-build" }

func (snapcraftBadRequestClassifier) Classify(_ context.Context, input Input) (Match, error) {
	return snapcraftErrorMatch(input, "badrequest", Match{
		Disposition: observation.Transient,
		Confidence:  0.95,
		Summary:     "Snapcraft reported a remote service failure.",
		Recovery:    RecoverySnapcraftBadRequest,
	}), nil
}
