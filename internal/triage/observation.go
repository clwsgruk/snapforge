package triage

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// AssessmentInput binds one failed run's redacted evidence to its stable finding
// and observation. AssessedAt is the repository collection time, not a later
// publisher clock, so replaying the same scan retains its source timestamps.
type AssessmentInput struct {
	Finding        observation.Finding
	ObservationRef string
	BaseSHA        string
	RunAttempt     int
	WorkflowPath   string
	Jobs           []JobEvidence
	Complete       bool
	AssessedAt     time.Time
}

// Assessment is the publishable deterministic triage result. AgentRequired is
// only a routing marker for a later sandboxed classifier; Assess never invokes
// an agent itself when the Service was constructed without one.
type Assessment struct {
	Classification observation.Classification `json:"classification"`
	PolicyRevision string                     `json:"policy_revision"`
	Recovery       RecoveryPolicy             `json:"recovery,omitempty"`
	Constraints    []RecoveryPolicy           `json:"constraints,omitempty"`
	Validation     []string                   `json:"validation,omitempty"`
	ReviewRequired bool                       `json:"review_required"`
	AgentRequired  bool                       `json:"agent_classification_required"`
}

// Assess runs job-aware deterministic classification and returns one immutable,
// redacted classification. The observation reference binds its stable identity.
func (s *Service) Assess(ctx context.Context, input AssessmentInput) (Assessment, error) {
	if input.Finding.Repository == "" || input.Finding.ID == "" || input.ObservationRef == "" || input.AssessedAt.IsZero() {
		return Assessment{}, fmt.Errorf("%w: assessment binding is incomplete", errInvalidFinding)
	}

	signal, jobs, err := s.ClassifyJobs(ctx, Input{
		Finding:      input.Finding,
		BaseSHA:      input.BaseSHA,
		WorkflowPath: input.WorkflowPath,
		RunAttempt:   input.RunAttempt,
	}, input.Jobs, input.Complete)
	if err != nil {
		return Assessment{}, err
	}

	// A known Pages deployment conflict needs live state review even when
	// every job agrees. Preserve the diagnosis without authorizing a rerun.
	if signal.Recovery == RecoveryPagesState {
		signal.Authoritative = false
		signal.ReviewRequired = true
	}

	signal.Summary = operation.Diagnostic(signal.Summary)
	for index, evidence := range signal.Evidence {
		signal.Evidence[index] = operation.Diagnostic(evidence)
	}

	classification := observation.Classification{
		ID:            AssessmentID(input.Finding.ID, input.ObservationRef, signal.ClassifierID),
		FindingID:     input.Finding.ID,
		Repository:    input.Finding.Repository,
		ClassifierID:  signal.ClassifierID,
		SourceURL:     input.Finding.SourceURL,
		Disposition:   signal.Disposition,
		Confidence:    signal.Confidence,
		Summary:       signal.Summary,
		Evidence:      slices.Clone(signal.Evidence),
		Authoritative: signal.Authoritative,
		CreatedAt:     input.AssessedAt.UTC().Truncate(time.Second),
	}
	if classification.Evidence == nil {
		classification.Evidence = []string{}
	}

	return Assessment{
		Classification: classification,
		PolicyRevision: PolicyRevision,
		Recovery:       signal.Recovery,
		Constraints:    slices.Clone(signal.Constraints),
		Validation:     slices.Clone(signal.Validation),
		ReviewRequired: signal.ReviewRequired,
		AgentRequired: !signal.Authoritative && (signal.ClassifierID == "unclassified" || signal.ClassifierID == "unclassified-job" || signal.ClassifierID == "unclassified-jobs") &&
			slices.ContainsFunc(jobs, func(job JobResult) bool {
				return job.ExcludedReason == "" && job.Job.Conclusion != "cancelled"
			}),
	}, nil
}

// AssessmentID returns the immutable classification identity for one finding,
// observation, policy revision and classifier.
func AssessmentID(findingID, observationRef, classifierID string) string {
	return operation.AssessmentID(findingID, observationRef, PolicyRevision, classifierID)
}

// ValidFor checks that a decoded assessment is redacted and bound to finding,
// observation and collection time. It deliberately does not re-run classification.
func (a Assessment) ValidFor(finding observation.Finding, observationRef string, assessedAt time.Time) bool {
	classification := a.Classification
	if finding.ID == "" || finding.Repository == "" || classification.FindingID != finding.ID ||
		classification.Repository != finding.Repository || classification.ID != AssessmentID(finding.ID, observationRef, classification.ClassifierID) ||
		(classification.SourceURL != "" && classification.SourceURL != finding.SourceURL) ||
		classification.ClassifierID == "" || !operation.IsDiagnostic(classification.ClassifierID) ||
		!operation.IsDiagnostic(classification.Summary) || classification.Evidence == nil ||
		!classification.CreatedAt.Equal(assessedAt.UTC().Truncate(time.Second)) || a.PolicyRevision != PolicyRevision ||
		math.IsNaN(classification.Confidence) || math.IsInf(classification.Confidence, 0) ||
		classification.Confidence < 0 || classification.Confidence > 1 ||
		classification.Authoritative && (a.AgentRequired || a.ReviewRequired) || !a.Recovery.Valid() {
		return false
	}

	switch classification.Disposition {
	case observation.Transient, observation.NonTransient, observation.Blocked, observation.Unknown:
	default:
		return false
	}

	for _, evidence := range classification.Evidence {
		if !operation.IsDiagnostic(evidence) {
			return false
		}
	}

	for _, policy := range a.Constraints {
		if !policy.Valid() {
			return false
		}
	}

	for _, validator := range a.Validation {
		if validator == "" || !operation.IsDiagnostic(validator) {
			return false
		}
	}

	return true
}
