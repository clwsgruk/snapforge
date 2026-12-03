package ledger

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) reserveScannedClassifications(coverage ScanCoverageAttempt, result operation.RepositoryScan) error {
	dashboard := &r.state.Dashboard
	if current := dashboard.LastScan; current != nil && coverage.OccurredAt.Before(current.CompletedAt) {
		return nil
	}

	for _, source := range result.ClassificationSources {
		if source.PolicyRevision != operation.ClassificationPolicyRevision {
			continue
		}

		id := source.ClassificationID(result.Repository)
		if _, exists := r.state.Operations[id]; exists {
			continue
		}

		child := databranch.Operation{
			ID: id, Kind: operation.KindClassify, Status: operation.StatusPending,
			Subject:   operation.Subject{Repository: result.Repository, FindingID: source.FindingID},
			CreatedAt: coverage.OccurredAt, UpdatedAt: coverage.OccurredAt,
			Phases: []databranch.Phase{}, ClassificationSource: &source,
		}

		if r.direct {
			if _, current := databranch.CurrentClassificationSource(r.state.Dashboard, child); !current {
				continue
			}
		}

		if verdict, reuse := r.reusableClassification(result.Repository, source); reuse {
			r.projectClassification(result.Repository, verdict)

			if !r.direct {
				if err := r.reserveClassifiedRepair(result.Repository, verdict); err != nil {
					return err
				}
			}

			continue
		}

		if r.direct && !r.claimClassification(&child, coverage) {
			continue
		}

		record := databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: child, Events: []databranch.EventReference{}}
		r.state.Operations[id] = record
		r.storeOperationProjection(child)

		if err := putRecord(r.changes, databranch.OperationPath(id), record); err != nil {
			return err
		}
	}

	return nil
}

type classificationCandidate struct {
	repository  string
	source      operation.ClassificationSource
	firstSeen   time.Time
	priorClaims int
}

func (r *reduction) reserveDirectClassifications(coverage ScanCoverageAttempt, results []scanRepositoryResult) error {
	d := r.state.Dashboard

	oldest := make(map[string]time.Time)
	for _, finding := range d.Findings {
		oldest[finding.ID] = finding.FirstSeenAt
	}

	var candidates []classificationCandidate

	for _, item := range results {
		for _, source := range item.result.ClassificationSources {
			candidates = append(candidates, classificationCandidate{
				repository: item.result.Repository, source: source, firstSeen: oldest[source.FindingID],
				priorClaims: priorClassificationClaims(d.Operations, item.result.Repository, source),
			})
		}
	}

	slices.SortFunc(candidates, func(a, b classificationCandidate) int {
		if a.priorClaims != b.priorClaims {
			return a.priorClaims - b.priorClaims
		}

		if order := a.firstSeen.Compare(b.firstSeen); order != 0 {
			return order
		}

		return strings.Compare(a.source.FindingID, b.source.FindingID)
	})

	for _, candidate := range candidates {
		result := operation.RepositoryScan{Repository: candidate.repository, ClassificationSources: []operation.ClassificationSource{candidate.source}}
		if err := r.reserveScannedClassifications(coverage, result); err != nil {
			return err
		}
	}

	return nil
}

func priorClassificationClaims(operations []databranch.Operation, repository string, source operation.ClassificationSource) int {
	var count int

	for _, previous := range operations {
		if previous.Subject.Repository == repository && previous.ClassificationSource != nil &&
			previous.ClassificationSource.SameEvidence(source) {
			count++
		}
	}

	return count
}

func (r *reduction) claimClassification(child *databranch.Operation, coverage ScanCoverageAttempt) bool {
	var owned int

	for _, previous := range r.state.Dashboard.Operations {
		if previous.Kind != operation.KindClassify {
			continue
		}

		if previous.Owner != nil && previous.Owner.Owns(coverage.Run) {
			owned++
		}

		if !previous.Status.Terminal() && previous.Subject.Repository == child.Subject.Repository &&
			previous.ClassificationSource != nil && previous.ClassificationSource.SameEvidence(*child.ClassificationSource) {
			return false
		}
	}

	if owned >= maxClassifications {
		return false
	}

	child.Owner = directOwner(coverage.Run)
	r.claims = append(r.claims, databranch.WorkItem{ID: child.ID, Repository: child.Subject.Repository, Route: string(child.Kind)})

	return true
}

// Repeated hourly observations of the exact same failed attempt and evidence
// can reuse a verified verdict when current deterministic rules still abstain.
func (r *reduction) reusableClassification(repo string, source operation.ClassificationSource) (operation.ClassificationResult, bool) {
	var latest *operation.ClassificationResult

	for _, op := range r.state.Dashboard.Operations {
		verdict := op.ClassificationResult
		if op.Subject.Repository != repo || verdict == nil || !verdict.Source.ObservedAt.Before(source.ObservedAt) ||
			!source.SameEvidence(verdict.Source) || (latest != nil && !verdict.Source.ObservedAt.After(latest.Source.ObservedAt)) {
			continue
		}

		latest = verdict
	}

	if latest == nil {
		return operation.ClassificationResult{}, false
	}

	reused := *latest
	reused.Source = source

	return reused, true
}

func (r *reduction) checkClassificationEvent(event operation.Envelope) (operation.Envelope, error) {
	record, found := r.state.Operations[event.OperationID]

	reservation := record.Operation
	if !found || reservation.ClassificationSource == nil || event.Run == nil {
		return event, fmt.Errorf("%w: classifier has no published scan reservation", ErrBindingConflict)
	}

	if err := checkOperationBinding(reservation, event); err != nil {
		return event, err
	}

	if !event.Status.Terminal() || (!event.IsRecovered() && event.Actor != operation.AutomaticRepairActor) {
		return event, fmt.Errorf("%w: classifier result is not an authenticated terminal event", ErrBindingConflict)
	}

	if event.Classification == nil {
		return event, nil
	}

	if event.Classification.Source != *reservation.ClassificationSource {
		return event, fmt.Errorf("%w: classifier result differs from its reservation", ErrBindingConflict)
	}

	if _, current := databranch.CurrentClassificationSource(r.state.Dashboard, reservation); !current && (!reservation.Status.Terminal() || supersedesRecovery(record, event)) {
		event.Classification = nil
		event.Outcome, event.Status = operation.OutcomeStaleBinding, operation.StatusFailed
		event.Reason = operation.ClassificationReason(event.Outcome)
	}

	return event, nil
}

func (r *reduction) projectClassification(repo string, verdict operation.ClassificationResult) {
	source := verdict.Source
	history := r.state.Dashboard.Classifications

	// The accepted scan batch retains the immutable deterministic assessment.
	// Publish only one classification for this observation in the read model,
	// so a newer scan can supersede the agent without a global revision bump.
	index := slices.IndexFunc(history, func(assessment observation.Classification) bool {
		return source.MatchesAssessment(repo, assessment)
	})
	if index < 0 {
		return
	}

	history[index] = observation.Classification{
		ID:        operation.AssessmentID(source.FindingID, source.ObservationRef, source.PolicyRevision, operation.ClassifierAgentID),
		FindingID: source.FindingID, Repository: repo, ClassifierID: operation.ClassifierAgentID,
		Disposition: verdict.Disposition, Confidence: verdict.Confidence, CreatedAt: source.ObservedAt,
		Authoritative: verdict.Disposition != observation.Unknown, Summary: classificationSummary(verdict.Disposition),
		Evidence: []string{},
	}
}

func classificationSummary(disposition observation.Disposition) string {
	switch disposition {
	case observation.Transient:
		return "Sandboxed triage identified a transient failure."
	case observation.NonTransient:
		return "Sandboxed triage identified a source defect."
	case observation.Blocked:
		return "Sandboxed triage identified an external blocker."
	default:
		return "Sandboxed triage did not identify an actionable cause."
	}
}

func (r *reduction) reserveClassifiedRepair(repo string, verdict operation.ClassificationResult) error {
	if verdict.Disposition != observation.NonTransient {
		return nil
	}

	dashboard := &r.state.Dashboard
	for _, finding := range dashboard.Findings {
		if finding.Repository != repo || !verdict.Source.MatchesFinding(finding) {
			continue
		}

		if _, eligible := databranch.CurrentSourceDefect(finding, dashboard.Classifications); eligible &&
			databranch.HasCurrentRepairCoverage(dashboard.LastScan, dashboard.Coverage, finding) {
			return r.reserveRepair(finding, r.now)
		}
	}

	return nil
}
