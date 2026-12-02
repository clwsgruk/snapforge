package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// ExtractFindings projects the stable finding identities from one redacted
// repository observation. IDs match the legacy reducer, while timestamps and
// observation references are supplied by the stateless scan boundary.
func ExtractFindings(repository, reference string, observed map[string]any, observedAt time.Time) ([]observation.Finding, error) {
	findings := make([]observation.Finding, 0)

	for _, value := range objectList(observed["failed_runs"]) {
		var run observation.WorkflowRun
		if err := convertJSON(value, &run); err != nil {
			return nil, fmt.Errorf("decode failed-run finding: %w", err)
		}

		run.Repository = repository
		fingerprint := "failed-run:" + run.WorkflowKind + ":" + run.HeadSHA
		summary := "Workflow " + run.Name + " failed"
		findings = append(findings, newObservedFinding(repository, "failed-run", fingerprint, reference, summary, run.AttemptURL(), observedAt))
	}

	for _, value := range objectList(observed["testing_issues"]) {
		var issue observation.Issue
		if err := convertJSON(value, &issue); err != nil {
			return nil, fmt.Errorf("decode testing-issue finding: %w", err)
		}

		summary := issue.Title
		if strings.TrimSpace(summary) == "" {
			summary = fmt.Sprintf("Testing issue #%d", issue.Number)
		}

		fingerprint := fmt.Sprintf("testing-issue:%d", issue.Number)
		findings = append(findings, newObservedFinding(repository, "testing-issue", fingerprint, reference, summary, issue.URL, observedAt))
	}

	for _, value := range objectList(observed["open_pull_requests"]) {
		var pullRequest observation.PullRequest
		if err := convertJSON(value, &pullRequest); err != nil {
			return nil, fmt.Errorf("decode pull-request finding: %w", err)
		}

		summary := pullRequest.Title
		if strings.TrimSpace(summary) == "" {
			summary = fmt.Sprintf("Pull request #%d", pullRequest.Number)
		}

		fingerprint := fmt.Sprintf("pull-request:%d", pullRequest.Number)
		findings = append(findings, newObservedFinding(repository, "pull-request", fingerprint, reference, summary, pullRequest.URL, observedAt))
	}

	for _, value := range objectList(observed["workflows"]) {
		var workflow observation.Workflow
		if err := convertJSON(value, &workflow); err != nil {
			return nil, fmt.Errorf("decode workflow finding: %w", err)
		}

		if fingerprint := workflow.InactivityFingerprint(); fingerprint != "" {
			findings = append(findings, newObservedFinding(repository, observation.WorkflowInactivity, fingerprint, reference,
				workflow.Name+" is disabled due to inactivity", workflow.URL, observedAt))
		}
	}

	slices.SortFunc(findings, func(left, right observation.Finding) int {
		return strings.Compare(left.ID, right.ID)
	})

	return findings, nil
}

func newObservedFinding(repository, kind, fingerprint, reference, summary, sourceURL string, observedAt time.Time) observation.Finding {
	observedAt = observedAt.UTC().Truncate(time.Second)

	return observation.Finding{
		ID:             findingIdentifier(repository, fingerprint),
		Repository:     repository,
		Kind:           kind,
		Fingerprint:    fingerprint,
		Status:         observation.FindingOpen,
		Summary:        redactedDiagnostic(summary),
		SourceURL:      publishedURL(sourceURL),
		ObservationRef: reference,
		FirstSeenAt:    observedAt.UTC(),
		LastSeenAt:     observedAt.UTC(),
	}
}

func findingIdentifier(repository, fingerprint string) string {
	hash := sha256.Sum256([]byte(repository + "\x00" + fingerprint))

	return "finding-" + hex.EncodeToString(hash[:16])
}

func objectList(value any) []map[string]any {
	result := []map[string]any{}

	items, _ := value.([]any)
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			result = append(result, object)
		}
	}

	return result
}
