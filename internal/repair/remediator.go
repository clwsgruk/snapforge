// Package repair admits claimed repairs, validates candidates and stages verified trees on forks.
package repair

import (
	"context"
	"errors"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	errAmbiguousRemediator = errors.New("more than one remediator matched the finding")
	errNoRemediator        = errors.New("no remediator matched the finding")
)

// Input is the immutable context supplied to one remediation attempt.
type Input struct {
	ExecutionID          string
	Iteration            int
	Finding              observation.Finding
	Classification       observation.Classification
	BaseSHA              string
	FailedHeadSHA        string
	ContextRef           string
	Guidance             string
	PreviousPatchPath    string
	ValidatorDiagnostics []string
}

// Result identifies the agent output for subsequent validation.
type Result struct {
	RemediatorID    string
	Summary         string
	IssueSummary    string
	HowToTest       string
	PRTitle         string
	Commits         []agent.Commit
	Workspace       string
	OutputDirectory string
	PatchPath       string
	LogPath         string
	Verification    []string
	Status          string
	Model           string
	InputTokens     int64
	OutputTokens    int64
	RunnerSeconds   int64
}

// Remediator owns an eligible finding and produces a patch without GitHub access.
type Remediator interface {
	ID() string
	Matches(Input) bool
	Remediate(context.Context, Input) (Result, error)
}

// Select returns the single matching remediator or an error if ownership is ambiguous.
func Select(registry []Remediator, input Input) (Remediator, error) {
	var selected Remediator

	for _, current := range registry {
		if !current.Matches(input) {
			continue
		}

		if selected != nil {
			return nil, errAmbiguousRemediator
		}

		selected = current
	}

	if selected == nil {
		return nil, errNoRemediator
	}

	return selected, nil
}
