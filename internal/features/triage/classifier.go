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
	Finding      harness.Finding
	Lines        []string
	BaseSHA      string
	WorkflowPath string
	JobName      string
	JobID        string
	Annotations  []string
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
	// ReviewRequired prevents agent fallback for contradictory or incomplete evidence.
	ReviewRequired bool
	// Recovery selects state-aware recovery instead of an immediate rerun.
	Recovery string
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
	signal, signals, err := s.classifyRules(ctx, input)
	if err != nil || signal.Authoritative || signal.ReviewRequired {
		return signal, signals, err
	}
	return s.classifyAgent(ctx, input, signals)
}

func (s *Service) classifyRules(ctx context.Context, input Input) (Signal, []Signal, error) {
	signals := []Signal{}
	var winner Signal
	conflicting := false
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
			if winner.Matched && (winner.Disposition != signal.Disposition || winner.Recovery != signal.Recovery) {
				conflicting = true
			}
			if !winner.Matched {
				winner = signal
			}
			winner.Validation = appendUnique(winner.Validation, signal.Validation...)
		}
	}
	if conflicting {
		return reviewSignal("conflicting-evidence", "Conflicting root-cause diagnostics require review; no automatic rerun or repair is safe.", signals), signals, nil
	}
	if winner.Matched {
		// A compiler diagnostic in the same failed job must not be hidden by
		// an unrelated transport failure or a downstream artifact symptom.
		for _, signal := range signals {
			if signal.ReviewRequired {
				return reviewSignal("conflicting-evidence", "Build diagnostics conflict with an automatic classification; inspect the failing phase.", signals), signals, nil
			}
		}
		return winner, signals, nil
	}
	return Signal{}, signals, nil
}

func (s *Service) classifyAgent(ctx context.Context, input Input, signals []Signal) (Signal, []Signal, error) {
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
	return Signal{ClassifierID: "unclassified", Matched: true, Disposition: harness.Unknown, Summary: "Available evidence did not support a safe automatic classification.", Evidence: input.Lines, Authoritative: false}, signals, nil
}

func appendUnique(values []string, additions ...string) []string {
	for _, addition := range additions {
		found := false
		for _, value := range values {
			found = found || value == addition
		}
		if !found {
			values = append(values, addition)
		}
	}
	return values
}

func reviewSignal(id, summary string, signals []Signal) Signal {
	result := Signal{ClassifierID: id, Matched: true, Disposition: harness.Unknown, Summary: summary, ReviewRequired: true}
	for _, signal := range signals {
		result.Evidence = append(result.Evidence, signal.Evidence...)
		result.Validation = appendUnique(result.Validation, signal.Validation...)
		if signal.Recovery == "pages-state" {
			result.Recovery = signal.Recovery
		}
	}
	return result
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
