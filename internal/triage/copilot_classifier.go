package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

type copilotClassifier struct{}

func (copilotClassifier) ID() string { return "copilot-model-configuration" }

func (copilotClassifier) Family() string { return "integration-configuration" }

func (copilotClassifier) Classify(_ context.Context, input Input) (Match, error) {
	evidence := []string{}
	copilotJob := strings.Contains(strings.ToLower(input.JobName+" "+input.WorkflowPath), "copilot")

	for _, line := range diagnosticLines(input) {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "the requested model is not supported") &&
			(copilotJob || strings.Contains(lower, "copilot")) {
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
		Summary:     "The Copilot integration rejected its configured model; select a supported model.",
		Evidence:    evidence,
	}, nil
}
