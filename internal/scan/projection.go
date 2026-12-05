package scan

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

func projectRepository(result RepositoryResult) (operation.RepositoryScan, error) {
	if !result.Complete {
		return incompleteRepository(result), nil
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
		findings[index].Summary = boundedDiagnostic(findings[index].Summary, operation.MaxRecordSummaryRunes)
	}

	classifications := make([]observation.Classification, len(result.Assessments))
	for index, assessment := range result.Assessments {
		classifications[index] = assessment.Classification
		classifications[index].GitHubJobTimeout = assessment.Classification.Authoritative &&
			assessment.Classification.Disposition == observation.Transient && assessment.Recovery == triage.RecoveryGitHubTimeout
		classifications[index].Summary = boundedDiagnostic(classifications[index].Summary, operation.MaxRecordSummaryRunes)
		classifications[index].Evidence = boundedEvidence(classifications[index].Evidence)
	}

	sources, err := classificationSources(result)
	if err != nil {
		return operation.RepositoryScan{}, err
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

func incompleteRepository(result RepositoryResult) operation.RepositoryScan {
	return operation.RepositoryScan{
		Repository: result.Repository,
		Complete:   false,
		Reason:     boundedDiagnostic(result.Error, operation.MaxRepositoryReasonRunes),
	}
}

func markRepositoryIncomplete(result *RepositoryResult, reason string) {
	result.Complete = false
	result.Error = reason
	result.ObservationRef = ""
	result.Observation = nil
	result.Findings = []observation.Finding{}
	result.Assessments = []triage.Assessment{}
}

const truncatedReason = "…[truncated]"

func boundedEvidence(evidence []string) []string {
	if len(evidence) > operation.MaxClassificationEvidence {
		evidence = evidence[:operation.MaxClassificationEvidence]
	}

	result := make([]string, len(evidence))
	for index, line := range evidence {
		result[index] = boundedDiagnostic(line, operation.MaxClassificationEvidenceRunes)
	}

	return result
}

func boundedDiagnostic(value string, limit int) string {
	for range 8 {
		value = redactedDiagnostic(value)
		if utf8.RuneCountInString(value) <= limit {
			return value
		}

		runes := []rune(value)
		markerLength := utf8.RuneCountInString(truncatedReason)
		value = string(runes[:limit-markerLength]) + truncatedReason
	}

	return "[diagnostic withheld]"
}
