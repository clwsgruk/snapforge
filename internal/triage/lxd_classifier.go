package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type lxdClassifier struct{}

func (lxdClassifier) ID() string { return "runner-lxd-access" }

func (lxdClassifier) Family() string { return "runner-configuration" }

func (lxdClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		additionalPermissions := strings.Contains(lower, "lxd requires additional permissions")

		socketDenied := strings.Contains(lower, "lxd unix socket") &&
			strings.Contains(lower, "not accessible: permission denied")
		if additionalPermissions || socketDenied {
			evidence = appendUnique(evidence, line)
		}
	}

	if len(evidence) == 0 {
		return Match{}, nil
	}

	return Match{
		Matched:     true,
		Disposition: observation.Blocked,
		Confidence:  1,
		Summary:     "The runner cannot access LXD; check its socket permissions and initialization.",
		Evidence:    evidence,
	}, nil
}
