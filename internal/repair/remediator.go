// Package repair admits claimed repairs, validates candidates and stages verified trees on forks.
package repair

import (
	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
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
	Summary         string
	IssueSummary    string
	HowToTest       string
	PRTitle         string
	Commits         []agent.Commit
	Workspace       string
	OutputDirectory string
	PatchPath       string
	Status          string
	Model           string
	InputTokens     int64
	OutputTokens    int64
	RunnerSeconds   int64
}
