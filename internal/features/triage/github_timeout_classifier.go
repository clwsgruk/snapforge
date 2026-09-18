package triage

import (
	"context"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var githubTimeoutAnnotation = regexp.MustCompile(`(?i)^the job has exceeded the maximum execution time of [0-9]+h[0-9]+m[0-9]+s\.?$`)

type githubTimeoutClassifier struct{}

func (githubTimeoutClassifier) ID() string { return "github-job-timeout" }

func (githubTimeoutClassifier) Family() string { return "github-execution" }

func (githubTimeoutClassifier) Classify(_ context.Context, input Input) (Match, error) {
	// Only check-run annotations are trusted. Workflow logs can quote the
	// platform message without the job itself having reached GitHub's limit.
	for _, line := range input.Annotations {
		if !githubTimeoutAnnotation.MatchString(strings.TrimSpace(line)) {
			continue
		}

		return Match{
			ClassifierID: "github-job-timeout",
			Matched:      true,
			Disposition:  harness.Transient,
			Confidence:   1,
			Summary:      "GitHub stopped the job at its maximum execution time; retry the timed-out job without a source patch.",
			Evidence:     []string{line},
			Recovery:     RecoveryGitHubTimeout,
		}, nil
	}

	return Match{}, nil
}
