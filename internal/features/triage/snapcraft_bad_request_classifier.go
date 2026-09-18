package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type snapcraftBadRequestClassifier struct{}

func (snapcraftBadRequestClassifier) ID() string { return "snapcraft-bad-request" }

func (snapcraftBadRequestClassifier) Family() string { return "snapcraft-remote-build" }

func (snapcraftBadRequestClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := snapcraftErrorEvidence(input, "badrequest")

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: harness.Transient,
		Confidence:  0.95,
		Summary:     "Snapcraft reported a remote service failure.",
		Evidence:    evidence,
		Recovery:    RecoverySnapcraftBadRequest,
	}, nil
}
