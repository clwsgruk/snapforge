// Package triage classifies repository findings through explicit classifier registries.
package triage

import (
	"context"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/harness"
)

// Input contains one repository finding and its bounded evidence.
type Input struct {
	Finding         harness.Finding
	Lines           []string
	BaseSHA         string
	WorkflowPath    string
	JobName         string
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
	Disposition   harness.Disposition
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
		return Signal{}, nil, errors.New("triage requires one repository-scoped finding")
	}

	signal, signals, err := s.classifyRules(ctx, input)
	if err != nil || signal.Authoritative || signal.ReviewRequired {
		return signal, signals, err
	}

	return s.classifyAgent(ctx, input, signals)
}

func (s *Service) classifyAgent(ctx context.Context, input Input, signals []Match) (Signal, []Match, error) {
	if s.agent != nil {
		signal, err := s.agent.Classify(ctx, input)
		if err != nil {
			return Signal{}, signals, fmt.Errorf("classifier %s: %w", s.agent.ID(), err)
		}

		if signal.Matched {
			if err := validateAgent(signal); err != nil {
				return Signal{}, signals, fmt.Errorf("classifier %s: %w", s.agent.ID(), err)
			}

			signal.ClassifierID = s.agent.ID()
			signal.Family = "agent"
			signal.Authoritative = !signal.ReviewRequired && signal.Confidence >= StrongConfidence &&
				(signal.Disposition == harness.Transient || signal.Disposition == harness.NonTransient || signal.Disposition == harness.Blocked)
			if signal.Authoritative {
				signal.Constraints = []RecoveryPolicy{RecoveryOrdinary}
			}

			signals = append(signals, Match{
				ClassifierID: signal.ClassifierID,
				Family:       "agent",
				Matched:      true,
				Disposition:  signal.Disposition,
				Confidence:   signal.Confidence,
				Summary:      signal.Summary,
				Evidence:     signal.Evidence,
				Recovery:     signal.Recovery,
				Validation:   signal.Validation,
				HumanReview:  signal.ReviewRequired,
			})

			return signal, signals, nil
		}
	}

	return Signal{
		ClassifierID:  "unclassified",
		Matched:       true,
		Disposition:   harness.Unknown,
		Summary:       "Available evidence did not support a safe automatic classification.",
		Evidence:      agentEvidence(input),
		Authoritative: false,
	}, signals, nil
}
