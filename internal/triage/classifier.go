// Package triage classifies repository findings through explicit classifier registries.
package triage

import (
	"context"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	errInvalidFinding     = errors.New("triage requires one repository-scoped finding")
	errInvalidAgentPolicy = errors.New("agent cannot supply recovery exceptions or validator requirements")
)

// Input contains one repository finding and its bounded evidence.
type Input struct {
	Finding         observation.Finding
	Lines           []string
	BaseSHA         string
	RunAttempt      int
	WorkflowPath    string
	JobName         string
	JobConclusion   string
	JobID           string
	Annotations     []string
	EvidenceVersion int
	LineSources     []LineSource
}

// Signal is a resolved decision or an untrusted agent result. Its historical wire
// field names are preserved for persisted assessments and durable workflow replay.
type Signal struct {
	ClassifierID  string
	Family        string
	Matched       bool
	Disposition   observation.Disposition
	Confidence    float64
	Summary       string
	Evidence      []string
	Authoritative bool
	// ReviewRequired prevents agent fallback for contradictory or incomplete evidence.
	ReviewRequired bool
	// Recovery selects state-aware recovery instead of an immediate rerun.
	Recovery RecoveryPolicy
	// Constraints retains all recovery contracts encountered, including on review.
	Constraints []RecoveryPolicy
	// Validation lists the failure-specific validators required before repair.
	Validation []string
}

// Classifier evaluates one finding, returning Matched=false when it abstains.
type Classifier interface {
	ID() string
	Classify(context.Context, Input) (Signal, error)
}

// Service resolves one authoritative result using an explicit ordered registry.
type Service struct {
	deterministic []Rule
	agent         Classifier
}

// New returns a triage service. The optional agent is only used when deterministic evidence is inconclusive.
func New(deterministic []Rule, agent Classifier) *Service {
	return &Service{
		deterministic: deterministic,
		agent:         agent,
	}
}

// Classify evaluates one job-local input without run completeness checks. It is
// intended for isolated evaluation; production finding decisions use ClassifyJobs.
func (s *Service) Classify(ctx context.Context, input Input) (Signal, []Match, error) {
	if input.Finding.Repository == "" {
		return Signal{}, nil, errInvalidFinding
	}

	signal, matches, err := s.classifyRules(ctx, input)
	if err != nil || signal.Authoritative || signal.ReviewRequired {
		return signal, matches, err
	}

	return s.classifyAgent(ctx, input, matches)
}

func (s *Service) classifyAgent(ctx context.Context, input Input, matches []Match) (Signal, []Match, error) {
	if s.agent == nil {
		return unclassifiedSignal(input), matches, nil
	}

	signal, err := s.agent.Classify(ctx, input)
	if err != nil {
		return Signal{}, matches, fmt.Errorf("classifier %s: %w", s.agent.ID(), err)
	}

	if !signal.Matched {
		return unclassifiedSignal(input), matches, nil
	}

	validateAgentErr := validateAgent(signal)
	if validateAgentErr != nil {
		return Signal{}, matches, fmt.Errorf("classifier %s: %w", s.agent.ID(), validateAgentErr)
	}

	// Validation has established a known disposition. Only a strong, non-unknown
	// diagnosis can authorize action, and an explicit review request still wins.
	signal.ClassifierID = s.agent.ID()
	signal.Family = "agent"

	signal.Authoritative = !signal.ReviewRequired &&
		signal.Disposition != observation.Unknown && signal.Confidence >= StrongConfidence
	if signal.Authoritative {
		signal.Constraints = []RecoveryPolicy{RecoveryOrdinary}
	}

	role := "weak"
	if signal.Authoritative {
		role = "representative"
	}

	if signal.ReviewRequired {
		role = "review-only"
	}

	matches = append(matches, Match{
		Role:         role,
		ClassifierID: signal.ClassifierID,
		Family:       signal.Family,
		Matched:      true,
		Disposition:  signal.Disposition,
		Confidence:   signal.Confidence,
		Summary:      signal.Summary,
		Evidence:     signal.Evidence,
		Recovery:     signal.Recovery,
		Validation:   signal.Validation,
		HumanReview:  signal.ReviewRequired,
	})

	return signal, matches, nil
}

func validateAgent(signal Signal) error {
	validateDiagnosisErr := validateDiagnosis(signal.Disposition, signal.Confidence, signal.Evidence, signal.Recovery)
	if validateDiagnosisErr != nil {
		return validateDiagnosisErr
	}

	// Agents diagnose ambiguity; they cannot manufacture platform-specific recovery
	// exceptions, validators, or an independent recovery contract.
	if signal.Recovery != RecoveryOrdinary || len(signal.Constraints) != 0 || len(signal.Validation) != 0 {
		return errInvalidAgentPolicy
	}

	return nil
}

func unclassifiedSignal(input Input) Signal {
	return Signal{
		ClassifierID:  "unclassified",
		Matched:       true,
		Disposition:   observation.Unknown,
		Summary:       "Available evidence did not support a safe automatic classification.",
		Evidence:      agentEvidence(input),
		Authoritative: false,
	}
}
