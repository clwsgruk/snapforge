package triage

import (
	"context"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type repositoryClassifier struct{}

func (repositoryClassifier) ID() string { return "repository-configuration" }

func (repositoryClassifier) Classify(_ context.Context, input Input) (Signal, error) {
	result := Signal{ClassifierID: "repository-configuration", Disposition: harness.NonTransient, Confidence: 1, Authoritative: true}
	for _, line := range input.Lines {
		lower := strings.ToLower(line)
		summary, validator := "", ""
		switch {
		case strings.Contains(lower, "deprecated version of `actions/upload-artifact: v3`") || strings.Contains(lower, "deprecated version of actions/upload-artifact: v3"):
			summary, validator = "The workflow references a retired upload-artifact version; update the action with workflow-specific validation.", "github-workflow"
		case strings.Contains(lower, "cannot use --build-on, architecture list is already set in snapcraft.yaml"):
			summary, validator = "The workflow's build-on argument conflicts with the Snapcraft project's architecture configuration.", "snapcraft-architecture"
		case strings.Contains(lower, "option 'mimetype'") && strings.Contains(lower, "already exists"):
			summary, validator = "A desktop entry contains a duplicate MimeType key; validate desktop entries as well as building the snap.", "desktop-entry"
		}
		if validator != "" {
			result.Matched = true
			result.Summary += summary + " "
			result.Evidence = append(result.Evidence, line)
			result.Validation = appendUnique(result.Validation, validator)
		}
	}
	if !result.Matched {
		return Signal{}, nil
	}
	result.Summary = strings.TrimSpace(result.Summary)
	return result, nil
}
