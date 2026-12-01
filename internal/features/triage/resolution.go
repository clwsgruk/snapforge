package triage

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	errInvalidRuleIdentity   = errors.New("classifier returned an invalid rule identity")
	errInvalidDisposition    = errors.New("invalid classification disposition")
	errInvalidConfidence     = errors.New("classification confidence must be finite and within [0,1]")
	errUnknownRecoveryPolicy = errors.New("unknown recovery policy")
	errMissingEvidence       = errors.New("actionable classification requires supporting evidence")
)

func (s *Service) classifyRules(ctx context.Context, input Input) (Signal, []Match, error) {
	matches := []Match{}

	for _, rule := range s.deterministic {
		match, err := rule.Classify(ctx, input)
		if err != nil {
			return Signal{}, matches, fmt.Errorf("classifier %s: %w", rule.ID(), err)
		}

		if !match.Matched {
			continue
		}

		if rule.ID() == "" || rule.Family() == "" || (match.ClassifierID != "" && match.ClassifierID != rule.ID()) {
			return Signal{}, matches, errInvalidRuleIdentity
		}

		match.ClassifierID = rule.ID()
		match.Family = rule.Family()
		match.EvidenceReferences = evidenceReferences(input, match.Evidence)

		validateDiagnosisErr := validateDiagnosis(match.Disposition, match.Confidence, match.Evidence, match.Recovery)
		if validateDiagnosisErr != nil {
			return Signal{}, matches, fmt.Errorf("classifier %s: %w", rule.ID(), validateDiagnosisErr)
		}

		matches = append(matches, match)
	}

	return resolveMatches(matches), matches, nil
}

func resolveMatches(matches []Match) Signal {
	decision := resolveDecision(matches)
	for i := range matches {
		m := &matches[i]
		switch {
		case m.HumanReview:
			m.Role = "review-only"
		case decision.ReviewRequired && (m.ConflictsWithAutomatic || (m.Disposition != observation.Unknown && m.Confidence >= StrongConfidence)):
			m.Role = "conflict"
		case m.Disposition == observation.Unknown || m.Confidence < StrongConfidence:
			m.Role = "weak"
		case m.ClassifierID == decision.ClassifierID:
			m.Role = "representative"
		default:
			m.Role = "supporting"
		}
	}

	return decision
}

func resolveDecision(matches []Match) Signal {
	var decision Signal

	requiresReview := false
	conflictsWithAutomatic := false

	for _, match := range matches {
		conflictsWithAutomatic = conflictsWithAutomatic || match.ConflictsWithAutomatic

		requiresReview = requiresReview || match.HumanReview
		if match.Disposition == observation.Unknown || match.Confidence < StrongConfidence {
			continue
		}

		if decision.Matched && (decision.Disposition != match.Disposition || decision.Recovery != match.Recovery) {
			requiresReview = true
		}

		if !decision.Matched {
			decision = Signal{
				ClassifierID:  match.ClassifierID,
				Family:        match.Family,
				Matched:       true,
				Disposition:   match.Disposition,
				Confidence:    match.Confidence,
				Summary:       match.Summary,
				Recovery:      match.Recovery,
				Authoritative: true,
			}
		}

		decision.Confidence = min(decision.Confidence, match.Confidence)
		decision.Evidence = appendUnique(decision.Evidence, match.Evidence...)
		decision.Validation = appendUnique(decision.Validation, match.Validation...)
		decision.Constraints = appendPolicies(decision.Constraints, match.Recovery)
	}

	if requiresReview || (decision.Matched && conflictsWithAutomatic) {
		return reviewSignal(
			"conflicting-evidence",
			"Conflicting or review-only diagnostics require human review; automatic recovery and agent fallback are disabled.",
			matches,
		)
	}

	slices.Sort(decision.Validation)

	return decision
}

func validateDiagnosis(disposition observation.Disposition, confidence float64, evidence []string, recovery RecoveryPolicy) error {
	if disposition != observation.Transient && disposition != observation.NonTransient && disposition != observation.Blocked && disposition != observation.Unknown {
		return errInvalidDisposition
	}

	if math.IsNaN(confidence) || math.IsInf(confidence, 0) || confidence < 0 || confidence > 1 {
		return errInvalidConfidence
	}

	if !recovery.Valid() {
		return errUnknownRecoveryPolicy
	}

	if disposition != observation.Unknown && confidence >= StrongConfidence {
		for _, line := range evidence {
			if strings.TrimSpace(line) != "" {
				return nil
			}
		}

		return errMissingEvidence
	}

	return nil
}

func appendUnique(values []string, additions ...string) []string {
	for _, addition := range additions {
		if !slices.Contains(values, addition) {
			values = append(values, addition)
		}
	}

	return values
}

func reviewSignal(id, summary string, matches []Match) Signal {
	result := Signal{
		ClassifierID:   id,
		Matched:        true,
		Disposition:    observation.Unknown,
		Summary:        summary,
		ReviewRequired: true,
	}

	for _, match := range matches {
		result.Evidence = appendUnique(result.Evidence, match.Evidence...)
		result.Validation = appendUnique(result.Validation, match.Validation...)
		result.Constraints = appendPolicies(result.Constraints, match.Recovery)
	}

	// Preserve the historical Pages field as well as the complete constraints set.
	if result.Requires(RecoveryPagesState) {
		result.Recovery = RecoveryPagesState
	}

	slices.Sort(result.Validation)

	return result
}
