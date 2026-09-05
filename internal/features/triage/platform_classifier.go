package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type platformClassifier struct{}

func (platformClassifier) ID() string { return "github-platform" }

func (platformClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	// Only check-run annotations are trusted as GitHub platform diagnostics.
	// Repository output can quote these phrases without a platform outage.
	for _, line := range input.Annotations {
		lower := strings.ToLower(strings.TrimSpace(line))
		if lower != "the job was not acquired by runner of type hosted even after multiple attempts" &&
			lower != "github actions has encountered an internal error when running your job." {
			continue
		}
		return Signal{
			ClassifierID: "github-platform", Matched: true, Disposition: harness.Transient, Confidence: 1,
			Summary:  "GitHub reported a hosted-runner allocation or internal Actions failure; retry the failed workflow without a source patch.",
			Evidence: []string{line}, Authoritative: true,
		}, nil
	}
	return Signal{}, nil
}
