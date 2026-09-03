// Package triage classifies repository findings through explicit classifier registries.
package triage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

// Input contains one repository finding and its bounded evidence.
type Input struct {
	Finding harness.Finding
	Lines   []string
	BaseSHA string
}

// Signal is one classifier's evidence-backed result or abstention.
type Signal struct {
	ClassifierID  string
	Matched       bool
	Disposition   harness.Disposition
	Confidence    float64
	Summary       string
	Evidence      []string
	Authoritative bool
}

// Classifier evaluates one finding, returning Matched=false when it abstains.
type Classifier interface {
	ID() string
	Classify(context.Context, Input) (Signal, error)
}

// Service resolves one authoritative result using an explicit ordered registry.
type Service struct {
	deterministic []Classifier
	agent         Classifier
}

// New returns a triage service. The optional agent is only used when deterministic evidence is inconclusive.
func New(deterministic []Classifier, agent Classifier) *Service {
	return &Service{deterministic: deterministic, agent: agent}
}

// Classify evaluates deterministic rules before the agent fallback.
func (s *Service) Classify(ctx context.Context, input Input) (Signal, []Signal, error) {
	if input.Finding.Repository == "" {
		return Signal{}, nil, errors.New("triage requires one repository-scoped finding")
	}
	signals := []Signal{}
	for _, classifier := range s.deterministic {
		signal, err := classifier.Classify(ctx, input)
		if err != nil {
			return Signal{}, signals, fmt.Errorf("classifier %s: %w", classifier.ID(), err)
		}
		if !signal.Matched {
			continue
		}
		signals = append(signals, signal)
		if signal.Authoritative && signal.Confidence >= 0.80 {
			return signal, signals, nil
		}
	}
	if s.agent != nil {
		signal, err := s.agent.Classify(ctx, input)
		if err != nil {
			return Signal{}, signals, fmt.Errorf("classifier %s: %w", s.agent.ID(), err)
		}
		if signal.Matched {
			signal.Authoritative = signal.Confidence >= 0.80 &&
				(signal.Disposition == harness.Transient || signal.Disposition == harness.NonTransient || signal.Disposition == harness.Blocked)
			signals = append(signals, signal)
			return signal, signals, nil
		}
	}
	return Signal{ClassifierID: "unclassified", Matched: true, Disposition: harness.Unknown, Summary: "Available evidence did not support a safe automatic classification.", Authoritative: false}, signals, nil
}

func matchingLines(lines []string, fragments ...string) []string {
	result := []string{}
	for _, line := range lines {
		lower := strings.ToLower(line)
		for _, fragment := range fragments {
			if strings.Contains(lower, fragment) {
				result = append(result, line)
				break
			}
		}
	}
	return result
}
