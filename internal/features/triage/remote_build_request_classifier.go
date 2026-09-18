package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

type remoteBuildRequestClassifier struct{}

func (remoteBuildRequestClassifier) ID() string { return "remote-build-request" }

func (remoteBuildRequestClassifier) Family() string { return "snapcraft-remote-build" }

func (remoteBuildRequestClassifier) Classify(_ context.Context, input Input) (Match, error) {
	for index, line := range input.Lines {
		lower := diagnosticText(line)
		generatedRepositoryMissing := strings.HasPrefix(lower, "could not find repository at path ~") &&
			strings.Contains(lower, "-craft-remote-build/+git/snapcraft-")
		submissionFailed := lower == "build request failed" && remoteBuildOperation(input, index)
		if !submissionFailed && !generatedRepositoryMissing {
			continue
		}

		return Match{
			ClassifierID: "remote-build-request",
			Matched:      true,
			Disposition:  harness.Transient,
			Confidence:   0.95,
			Summary:      "Snapcraft could not submit the remote build request; retry without changing repository source.",
			Evidence:     []string{line},
		}, nil
	}

	return Match{}, nil
}

func remoteBuildOperation(input Input, index int) bool {
	for _, line := range input.Lines[operationStart(input, index) : index+1] {
		command := diagnosticText(line)
		command = strings.TrimPrefix(command, "##[group]")
		command = strings.TrimPrefix(command, "run ")
		command = strings.TrimPrefix(command, "sudo ")
		if command == "snapcraft remote-build" || strings.HasPrefix(command, "snapcraft remote-build ") {
			return true
		}
	}

	return false
}
