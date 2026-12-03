package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) mergeRepository(coverage ScanCoverageAttempt, result operation.RepositoryScan) error {
	if !result.Complete || result.Observation == nil {
		return nil
	}

	collectedAt, err := time.Parse(time.RFC3339, result.Observation.CollectedAt)
	if err != nil {
		return fmt.Errorf("parse validated observation time: %w", err)
	}

	collectedAt = collectedAt.UTC()

	entry, found := r.repositoryCoverage(result.Repository)

	newer := !found || entry.CollectedAt.IsZero() || collectedAt.After(entry.CollectedAt)
	if found && !entry.CollectedAt.IsZero() && !collectedAt.After(entry.CollectedAt) {
		// Equal and older results change neither observations nor findings.
		return nil
	}

	if newer {
		r.mergeObservation(result)
		entry = databranch.RepositoryCoverage{Repository: result.Repository, CollectedAt: collectedAt, ScanID: coverage.Scan.ID}
		r.storeRepositoryCoverage(entry)
	}

	if err := r.mergeFindings(coverage.Scan.ID, result, collectedAt, newer, true); err != nil {
		return err
	}

	if newer {
		if err := r.mergeClassifications(result); err != nil {
			return err
		}
	}

	if r.direct {
		return nil
	}

	if err := r.reserveScannedClassifications(coverage, result); err != nil {
		return err
	}

	return r.reserveScannedRepairs(coverage, result)
}

func (r *reduction) repositoryCoverage(name string) (databranch.RepositoryCoverage, bool) {
	for _, entry := range r.state.Dashboard.Coverage {
		if entry.Repository == name {
			return entry, true
		}
	}

	return databranch.RepositoryCoverage{}, false
}

func (r *reduction) storeRepositoryCoverage(entry databranch.RepositoryCoverage) {
	for index, current := range r.state.Dashboard.Coverage {
		if current.Repository == entry.Repository {
			r.state.Dashboard.Coverage[index] = entry

			return
		}
	}

	r.state.Dashboard.Coverage = append(r.state.Dashboard.Coverage, entry)
}

func (r *reduction) mergeObservation(result operation.RepositoryScan) {
	name := result.Repository
	observed := result.Observation
	current := &r.state.Dashboard.Observations

	current.FailedRuns = replaceRepositoryItems(current.FailedRuns, observed.FailedRuns, name, func(item observation.WorkflowRun) string { return item.Repository })
	current.InProgressRuns = replaceRepositoryItems(current.InProgressRuns, observed.InProgressRuns, name, func(item observation.WorkflowRun) string { return item.Repository })
	current.WorkflowFilenameDrift = replaceRepositoryItems(current.WorkflowFilenameDrift, observed.WorkflowFilenameDrift, name, func(item observation.Workflow) string { return item.Repository })
	current.PullRequests = replaceRepositoryItems(current.PullRequests, observed.PullRequests, name, func(item observation.PullRequest) string { return item.Repository })
	current.TestingIssues = replaceRepositoryItems(current.TestingIssues, observed.TestingIssues, name, func(item observation.Issue) string { return item.Repository })
	current.ConfigErrors = replaceRepositoryItems(current.ConfigErrors, observed.ConfigErrors, name, func(item observation.ConfigError) string { return item.Scope })

	disabled := make([]observation.Workflow, 0)

	for _, workflow := range observed.Workflows {
		if workflow.State == "disabled" || strings.HasPrefix(workflow.State, "disabled_") {
			disabled = append(disabled, workflow)
		}
	}

	current.DisabledWorkflows = replaceRepositoryItems(current.DisabledWorkflows, disabled, name, func(item observation.Workflow) string { return item.Repository })
}

func replaceRepositoryItems[T any](current, additions []T, name string, repository func(T) string) []T {
	result := make([]T, 0, len(current)+len(additions))
	for _, item := range current {
		if repository(item) != name {
			result = append(result, item)
		}
	}

	result = append(result, additions...)

	return result
}

func (r *reduction) mergeFindings(scanID string, result operation.RepositoryScan, collectedAt time.Time, includeIncoming, resolve bool) error {
	findings := make(map[string]observation.Finding, len(r.state.Dashboard.Findings))
	for _, finding := range r.state.Dashboard.Findings {
		findings[finding.ID] = finding
	}

	result.Findings = slices.Clone(result.Findings)
	for i, incoming := range result.Findings {
		if incoming.Kind == observation.WorkflowInactivity {
			result.Findings[i].ID = inactivityEpisode(incoming, r.state.Dashboard.Findings)
		}
	}

	present := make(map[string]bool, len(result.Findings))
	for _, finding := range result.Findings {
		present[finding.ID] = true
	}

	if resolve {
		for id, previous := range findings {
			if previous.Repository != result.Repository || present[id] || previous.Status == observation.FindingResolved {
				continue
			}

			previous.Status = observation.FindingResolved
			previous.ResolvedAt = collectedAt

			findings[id] = previous
			if err := r.writeFinding(previous); err != nil {
				return err
			}
		}
	}

	if includeIncoming {
		for _, incoming := range result.Findings {
			previous, exists := findings[incoming.ID]
			if exists && previous.Repository != incoming.Repository {
				return fmt.Errorf("%w: finding %s changed repository", ErrBindingConflict, incoming.ID)
			}

			if incoming.FirstSeenAt.IsZero() {
				incoming.FirstSeenAt = collectedAt
			}

			if exists && !previous.FirstSeenAt.IsZero() {
				incoming.FirstSeenAt = previous.FirstSeenAt
			}

			if exists && incoming.LastSeenAt.Before(previous.LastSeenAt) {
				incoming.LastSeenAt = previous.LastSeenAt
			} else {
				incoming.LastSeenAt = collectedAt
			}

			if incoming.ObservationRef == "" {
				incoming.ObservationRef = scanID
			}

			incoming.Status = observation.FindingOpen
			incoming.ResolvedAt = time.Time{}
			findings[incoming.ID] = incoming

			if !exists || previous != incoming {
				if err := r.writeFinding(incoming); err != nil {
					return err
				}
			}
		}
	}

	r.state.Dashboard.Findings = r.state.Dashboard.Findings[:0]
	for _, finding := range findings {
		r.state.Dashboard.Findings = append(r.state.Dashboard.Findings, finding)
	}

	return nil
}

// A workflow can be disabled again after a complete scan observed it active.
// Only that observed transition starts a new actionable episode.
func inactivityEpisode(incoming observation.Finding, previous []observation.Finding) string {
	var resolved time.Time

	for _, finding := range previous {
		if finding.Kind != incoming.Kind || finding.Repository != incoming.Repository || finding.Fingerprint != incoming.Fingerprint {
			continue
		}

		if finding.Status == observation.FindingOpen {
			return finding.ID
		}

		if finding.ResolvedAt.After(resolved) {
			resolved = finding.ResolvedAt
		}
	}

	if resolved.IsZero() {
		return incoming.ID
	}

	hash := sha256.Sum256([]byte(incoming.ID + ":" + resolved.UTC().Format(time.RFC3339)))

	return fmt.Sprintf("finding-%x", hash[:16])
}

func (r *reduction) writeFinding(finding observation.Finding) error {
	path, err := findingPath(finding.ID)
	if err != nil {
		return err
	}

	return putRecord(r.changes, path, FindingRecord{SchemaVersion: databranch.RecordSchemaVersion, Finding: finding})
}

func (r *reduction) mergeClassifications(result operation.RepositoryScan) error {
	for _, incoming := range result.Classifications {
		found := false

		for _, previous := range r.state.Dashboard.Classifications {
			if previous.ID != incoming.ID {
				continue
			}

			found = true

			if previous.Repository != result.Repository {
				return fmt.Errorf("%w: classification %s changed repository", ErrBindingConflict, incoming.ID)
			}

			previousJSON, previousErr := json.Marshal(previous)

			incomingJSON, incomingErr := json.Marshal(incoming)
			if previousErr != nil || incomingErr != nil {
				return fmt.Errorf("compare immutable classification %s: %w", incoming.ID, errors.Join(previousErr, incomingErr))
			}

			if !bytes.Equal(previousJSON, incomingJSON) {
				return fmt.Errorf("%w: classification %s", ErrEventConflict, incoming.ID)
			}
		}

		if !found {
			r.state.Dashboard.Classifications = append(r.state.Dashboard.Classifications, incoming)
		}
	}

	return nil
}

func unionStrings(groups ...[]string) []string {
	set := make(map[string]bool)

	for _, group := range groups {
		for _, value := range group {
			set[value] = true
		}
	}

	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}

	slices.Sort(result)

	return result
}

func sameMonitorRun(left, right operation.Run) bool {
	return left.Repository == right.Repository && left.Workflow == right.Workflow && left.ID == right.ID
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}

	leftSet := make(map[string]bool, len(left))
	for _, value := range left {
		leftSet[value] = true
	}

	for _, value := range right {
		if !leftSet[value] {
			return false
		}
	}

	return true
}
