package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
)

var errDuplicateFailure = errors.New("multiple failed attempts share one finding identity")

// failedRun keeps private acquisition details alongside the run that produced
// them. Only the embedded WorkflowRun is part of a published observation.
type failedRun struct {
	observation.WorkflowRun
	Details struct {
		Jobs     []databranch.JobEvidence `json:"job_evidence"`
		Complete bool                     `json:"evidence_complete"`
	} `json:"details"`
}

// extractFindings derives stable IDs from repository and fingerprint.
// For failed runs the workflow kind and head SHA keep reruns on the same finding.
func extractFindings(repository, reference string, observed map[string]any, observedAt time.Time) ([]observation.Finding, map[string]failedRun, error) {
	runs := make(map[string]failedRun)

	findings, err := decodeFindings(repository, observed, runs)
	if err != nil {
		return nil, nil, err
	}

	observedAt = observedAt.UTC().Truncate(time.Second)

	for i := range findings {
		finding := &findings[i]
		finding.ID = findingIdentifier(repository, finding.Fingerprint)
		finding.Repository = repository
		finding.Status = observation.FindingOpen
		finding.ObservationRef = reference
		finding.FirstSeenAt = observedAt
		finding.LastSeenAt = observedAt
		finding.Summary = redactedDiagnostic(finding.Summary)
		finding.SourceURL = publishedURL(finding.SourceURL)
	}

	slices.SortFunc(findings, func(left, right observation.Finding) int {
		return strings.Compare(left.ID, right.ID)
	})

	return findings, runs, nil
}

func decodeFindings(repository string, observed map[string]any, runs map[string]failedRun) ([]observation.Finding, error) {
	findings, err := decodeFailedRuns(repository, objectList(observed["failed_runs"]), runs)
	if err != nil {
		return nil, err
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

		findings = append(findings, observation.Finding{
			Kind:        "testing-issue",
			Fingerprint: fmt.Sprintf("testing-issue:%d", issue.Number),
			Summary:     summary,
			SourceURL:   issue.URL,
		})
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

		findings = append(findings, observation.Finding{
			Kind:        "pull-request",
			Fingerprint: fmt.Sprintf("pull-request:%d", pullRequest.Number),
			Summary:     summary,
			SourceURL:   pullRequest.URL,
		})
	}

	for _, value := range objectList(observed["workflows"]) {
		var workflow observation.Workflow
		if err := convertJSON(value, &workflow); err != nil {
			return nil, fmt.Errorf("decode workflow finding: %w", err)
		}

		if fingerprint := workflow.InactivityFingerprint(); fingerprint != "" {
			findings = append(findings, observation.Finding{
				Kind:        observation.WorkflowInactivity,
				Fingerprint: fingerprint,
				Summary:     workflow.Name + " is disabled due to inactivity",
				SourceURL:   workflow.URL,
			})
		}
	}

	return findings, nil
}

func decodeFailedRuns(repository string, values []map[string]any, runs map[string]failedRun) ([]observation.Finding, error) {
	findings := make([]observation.Finding, 0, len(values))

	for _, value := range values {
		var run failedRun
		if err := convertJSON(value, &run); err != nil {
			return nil, fmt.Errorf("decode failed-run finding: %w", err)
		}

		run.Repository = repository

		fingerprint := "failed-run:" + run.WorkflowKind + ":" + run.HeadSHA
		if _, duplicate := runs[fingerprint]; duplicate {
			return nil, errDuplicateFailure
		}

		runs[fingerprint] = run
		findings = append(findings, observation.Finding{
			Kind:        "failed-run",
			Fingerprint: fingerprint,
			Summary:     observedFailureSummary(run.Name, value["details"]),
			SourceURL:   run.AttemptURL(),
		})
	}

	return findings, nil
}

// observedFailureSummary uses the already-redacted jobs from the observed attempt.
func observedFailureSummary(workflow string, detailsValue any) string {
	details, _ := detailsValue.(map[string]any)
	jobs := objectList(details["failed_jobs"])

	for _, job := range jobs {
		if job["conclusion"] != "failure" {
			continue
		}

		summary := failedStepOrJob(job)
		// The observation pools check annotations. Attribute one to a job
		// only when all annotations belong to that single failed job.
		if len(jobs) == 1 {
			summary = strings.TrimSpace(summary + " " + failureAnnotation(details))
		}

		if summary != "" {
			return summary
		}
	}

	return "Workflow " + workflow + " failed"
}

func failedStepOrJob(job map[string]any) string {
	for _, step := range objectList(job["steps"]) {
		name, _ := step["name"].(string)
		if step["conclusion"] == "failure" && name != "" {
			return fmt.Sprintf("Step “%s” failed.", name)
		}
	}

	if name, _ := job["name"].(string); name != "" {
		return fmt.Sprintf("Job “%s” failed.", name)
	}

	return ""
}

func failureAnnotation(details map[string]any) string {
	for _, annotation := range objectList(details["annotations"]) {
		message, _ := annotation["message"].(string)
		if annotation["annotation_level"] == "failure" && strings.TrimSpace(message) != "" {
			return message
		}
	}

	return ""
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
