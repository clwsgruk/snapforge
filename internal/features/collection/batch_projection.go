package collection

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func projectBatchRepository(result RepositoryResult, enableClassification bool) (operation.RepositoryScan, error) {
	if !result.Complete {
		return incompleteBatchRepository(result), nil
	}

	data, err := json.Marshal(result.Observation)
	if err != nil {
		return operation.RepositoryScan{}, fmt.Errorf("encode repository observation: %w", err)
	}

	var observed observation.Observation
	if err := json.Unmarshal(data, &observed); err != nil {
		return operation.RepositoryScan{}, fmt.Errorf("decode repository observation: %w", err)
	}

	observed.Repositories = []string{result.Repository}

	findings := slices.Clone(result.Findings)
	for index := range findings {
		findings[index].Summary = boundedDiagnostic(findings[index].Summary, maxRepositorySummaryRunes)
	}

	classifications := make([]harness.Classification, len(result.Assessments))
	for index, assessment := range result.Assessments {
		classifications[index] = assessment.Classification
		classifications[index].Summary = boundedDiagnostic(classifications[index].Summary, maxRepositorySummaryRunes)
		classifications[index].Evidence = boundedEvidence(classifications[index].Evidence)
	}

	var sources []operation.ClassificationSource
	if enableClassification {
		sources, err = classificationSources(result)
		if err != nil {
			return operation.RepositoryScan{}, err
		}
	}

	return operation.RepositoryScan{
		Repository:            result.Repository,
		Complete:              true,
		Observation:           &observed,
		Findings:              findings,
		Classifications:       classifications,
		ClassificationSources: sources,
	}, nil
}
