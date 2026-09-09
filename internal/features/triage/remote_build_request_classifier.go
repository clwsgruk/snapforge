package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type remoteBuildRequestClassifier struct{}

func (remoteBuildRequestClassifier) ID() string { return "remote-build-request" }

func (remoteBuildRequestClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	for _, line := range input.Lines {
		if !strings.Contains(strings.ToLower(line), "build request failed") {
			continue
		}
		return Signal{
			ClassifierID: "remote-build-request", Matched: true, Disposition: harness.Transient, Confidence: 0.95,
			Summary:  "Snapcraft could not submit the remote build request; retry without changing repository source.",
			Evidence: []string{line}, Authoritative: true,
		}, nil
	}
	return Signal{}, nil
}
