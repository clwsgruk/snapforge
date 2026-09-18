package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type unsupportedSnapcraftBaseClassifier struct{}

func (unsupportedSnapcraftBaseClassifier) ID() string { return "unsupported-snapcraft-base" }

func (unsupportedSnapcraftBaseClassifier) Family() string { return "snapcraft-remote-build" }

func (unsupportedSnapcraftBaseClassifier) Classify(_ context.Context, input Input) (Match, error) {
	const signature = "is not supported by this version of snapcraft"
	if !strings.Contains(strings.ToLower(strings.Join(diagnosticLines(input), "\n")), signature) {
		return Match{}, nil
	}

	return Match{
		ClassifierID: "unsupported-snapcraft-base",
		Matched:      true,
		Disposition:  harness.Blocked,
		Confidence:   1,
		Summary:      "The build service's Snapcraft version does not support the snap's required base. Resolution depends on the service upgrading Snapcraft or the project becoming able to move to a supported base.",
		Evidence:     matchingLines(diagnosticLines(input), signature),
	}, nil
}
