package triage

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// Match records one diagnosis and its constraints, never permission to act.
// A zero Match is an abstention. The service adds the registered rule's identity
// and evidence references; it also records agent diagnoses in this audit shape.
type Match struct {
	// Role explains this diagnosis in the job resolver; it never grants authority.
	Role               string `json:",omitempty"`
	ClassifierID       string
	Family             string
	Matched            bool
	Disposition        observation.Disposition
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
