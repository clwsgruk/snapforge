package triage

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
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
			return Signal{}, matches, errors.New("classifier returned an invalid rule identity")
		}

		match.ClassifierID = rule.ID()
		match.Family = rule.Family()
		match.EvidenceReferences = evidenceReferences(input, match.Evidence)
		if err := validateDiagnosis(match.Disposition, match.Confidence, match.Evidence, match.Recovery); err != nil {
			return Signal{}, matches, fmt.Errorf("classifier %s: %w", rule.ID(), err)
		}

		matches = append(matches, match)
	}

	return resolveMatches(matches), matches, nil
}

func resolveMatches(matches []Match) Signal {
	var winner Signal
	conflicting, conditional, human := false, false, false

	for _, match := range matches {
		conditional = conditional || match.ConflictsWithAutomatic
		human = human || match.HumanReview
		if match.Disposition == harness.Unknown || match.Confidence < StrongConfidence {
			continue
		}

		if winner.Matched && (winner.Disposition != match.Disposition || winner.Recovery != match.Recovery) {
			conflicting = true
		}

		if !winner.Matched {
			winner = Signal{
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

		winner.Confidence = min(winner.Confidence, match.Confidence)
		winner.Evidence = appendUnique(winner.Evidence, match.Evidence...)
		winner.Validation = appendUnique(winner.Validation, match.Validation...)
		winner.Constraints = appendPolicies(winner.Constraints, match.Recovery)
	}

	if human || conflicting || (winner.Matched && conditional) {
		return reviewSignal(
			"conflicting-evidence",
			"Conflicting or review-only diagnostics require human review; automatic recovery and agent fallback are disabled.",
			matches,
		)
	}

	slices.Sort(winner.Validation)

	return winner
}

func validateDiagnosis(disposition harness.Disposition, confidence float64, evidence []string, recovery RecoveryPolicy) error {
	if disposition != harness.Transient && disposition != harness.NonTransient && disposition != harness.Blocked && disposition != harness.Unknown {
		return errors.New("invalid classification disposition")
	}

	if math.IsNaN(confidence) || math.IsInf(confidence, 0) || confidence < 0 || confidence > 1 {
		return errors.New("classification confidence must be finite and within [0,1]")
	}

	if !recovery.Valid() {
		return errors.New("unknown recovery policy")
	}

	if disposition != harness.Unknown && confidence >= StrongConfidence {
		for _, line := range evidence {
			if strings.TrimSpace(line) != "" {
				return nil
			}
		}

		return errors.New("actionable classification requires supporting evidence")
	}

	return nil
}

func validateAgent(signal Signal) error {
	if err := validateDiagnosis(signal.Disposition, signal.Confidence, signal.Evidence, signal.Recovery); err != nil {
		return err
	}

	// Agents diagnose ambiguity; they cannot manufacture platform-specific recovery
	// exceptions, validators, or an independent recovery contract.
	if signal.Recovery != RecoveryOrdinary || len(signal.Constraints) != 0 || len(signal.Validation) != 0 {
		return errors.New("agent cannot supply recovery exceptions or validator requirements")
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

func appendPolicies(values []RecoveryPolicy, additions ...RecoveryPolicy) []RecoveryPolicy {
	for _, addition := range additions {
		if !slices.Contains(values, addition) {
			values = append(values, addition)
		}
	}

	slices.Sort(values)

	return values
}

func reviewSignal(id, summary string, matches []Match) Signal {
	result := Signal{
		ClassifierID:   id,
		Matched:        true,
		Disposition:    harness.Unknown,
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

// Requires includes historical decisions that predate the Constraints field.
func (s Signal) Requires(policy RecoveryPolicy) bool {
	return s.Recovery == policy || slices.Contains(s.Constraints, policy)
}

// KnownRecovery rejects unknown stored recovery contracts without interpreting
// them as the ordinary default. Historical empty recovery remains supported.
func (s Signal) KnownRecovery() bool {
	if !s.Recovery.Valid() {
		return false
	}

	for _, policy := range s.Constraints {
		if !policy.Valid() {
			return false
		}
	}

	return true
}

func matchingLines(lines []string, fragments ...string) []string {
	result := []string{}

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}

		lower := strings.ToLower(line)

		for _, fragment := range fragments {
			if strings.Contains(lower, fragment) {
				result = appendUnique(result, line)
				break
			}
		}
	}

	return result
}
