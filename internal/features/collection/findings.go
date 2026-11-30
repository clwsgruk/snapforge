package collection

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// ExtractFindings projects the stable finding identities from one redacted
// repository observation. IDs match the legacy reducer, while timestamps and
// observation references are supplied by the stateless scan boundary.
func ExtractFindings(repository, reference string, observation map[string]any, observedAt time.Time) ([]harness.Finding, error) {
	findings := make([]harness.Finding, 0)

	for _, value := range objectList(observation["failed_runs"]) {
		var run snapshot.WorkflowRun
		if err := convertJSON(value, &run); err != nil {
			return nil, fmt.Errorf("decode failed-run finding: %w", err)
		}

		run.Repository = repository
		fingerprint := "failed-run:" + run.WorkflowKind + ":" + run.HeadSHA
		summary := "Workflow " + run.Name + " failed"
		findings = append(findings, newObservedFinding(repository, "failed-run", fingerprint, reference, summary, run.AttemptURL(), observedAt))
	}

	for _, value := range objectList(observation["testing_issues"]) {
		var issue snapshot.Issue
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

	for _, value := range objectList(observation["open_pull_requests"]) {
		var pullRequest snapshot.PullRequest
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

	slices.SortFunc(findings, func(left, right harness.Finding) int {
		return strings.Compare(left.ID, right.ID)
	})

	return findings, nil
}

func newObservedFinding(repository, kind, fingerprint, reference, summary, sourceURL string, observedAt time.Time) harness.Finding {
	observedAt = observedAt.UTC().Truncate(time.Second)

	return harness.Finding{
		ID:             findingIdentifier(repository, fingerprint),
		Repository:     repository,
		Kind:           kind,
		Fingerprint:    fingerprint,
		Status:         harness.FindingOpen,
		Summary:        operation.Diagnostic(summary),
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
