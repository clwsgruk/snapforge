package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/harness"
)

// Match reports a deterministic diagnosis and its constraints, never permission
// to act. A zero Match is an abstention. Rule identity and family come from the registry.
type Match struct {
	ClassifierID       string
	Family             string
	Matched            bool
	Disposition        harness.Disposition
	Confidence         float64
	Summary            string
	Evidence           []string
	EvidenceReferences []EvidenceReference
	Recovery           RecoveryPolicy
	Validation         []string
	// HumanReview forbids agent fallback regardless of other matches.
	HumanReview bool
	// ConflictsWithAutomatic permits analysis alone, but vetoes a strong diagnosis.
	ConflictsWithAutomatic bool
}

// Rule evaluates one job's evidence. Errors fail classification; they are not diagnoses.
type Rule interface {
	ID() string
	Family() string
	Classify(context.Context, Input) (Match, error)
}
