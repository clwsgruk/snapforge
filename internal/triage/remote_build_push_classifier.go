package triage

import (
	"context"
	"regexp"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// Scope retries to Snapcraft's generated Launchpad repository, including URLs
// whose credentials have been masked by GitHub. Ordinary Git push errors abstain.
var remoteBuildPushFailure = regexp.MustCompile(`^git operation failed with: could not push 'head' to '(https://([^'/]+@)?|\*{3})git\.launchpad\.net/~[^'/]+/[^'/]+-craft-remote-build/\+git/snapcraft-[^']+' with refspec '[^']+' for the git repository in '[^']*/\.cache/snapcraft/remote-build/snapcraft-[^']+/repo'\.$`)

type remoteBuildPushClassifier struct{}

func (remoteBuildPushClassifier) ID() string { return "remote-build-push" }

func (remoteBuildPushClassifier) Family() string { return "snapcraft-remote-build" }

func (remoteBuildPushClassifier) Classify(_ context.Context, input Input) (Match, error) {
	for _, line := range input.Lines {
		if !remoteBuildPushFailure.MatchString(diagnosticText(line)) {
			continue
		}

		return Match{
			Matched:     true,
			Disposition: observation.Transient,
			Confidence:  0.95,
			Summary:     "Snapcraft could not push its generated remote-build repository to Launchpad; retry without changing repository source.",
			Evidence:    []string{line},
		}, nil
	}

	return Match{}, nil
}
