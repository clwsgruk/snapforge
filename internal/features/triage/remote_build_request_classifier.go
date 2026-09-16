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
		lower := strings.ToLower(line)
		generatedRepositoryMissing := strings.Contains(lower, "could not find repository at path ~") &&
			strings.Contains(lower, "-craft-remote-build/+git/snapcraft-")
		if !strings.Contains(lower, "build request failed") && !generatedRepositoryMissing {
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
