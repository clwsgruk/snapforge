// Package agent runs sandboxed classification and repair tasks and collects public evidence.
package agent

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// Purpose describes why an agent is being delegated work.
type Purpose = operation.AgentPurpose

const (
	// Classify asks an agent to classify inconclusive evidence.
	Classify Purpose = "classify"
	// Remediate asks an agent to produce a repository patch.
	Remediate Purpose = "remediate"
)

// Task is the input supplied to an agent delegation.
type Task = operation.AgentTask

// Feedback carries the preceding candidate and validator diagnostics.
type Feedback = operation.AgentFeedback

// Commit describes one logical change for the authenticated harness to commit.
// Paths are exact repository-relative filenames, each assigned to only one commit.
type Commit struct {
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Paths   []string `json:"paths"`
}

// Result is the provider-neutral structured output from an agent attempt.
type Result struct {
	publicAnswer []byte
	validatedFor Purpose
	Status       string   `json:"status"`
	Summary      string   `json:"summary"`
	IssueSummary string   `json:"issue_summary,omitempty"`
	HowToTest    string   `json:"how_to_test,omitempty"`
	PRTitle      string   `json:"pr_title,omitempty"`
	Commits      []Commit `json:"commits,omitempty"`
	Disposition  string   `json:"disposition,omitempty"`
	Confidence   float64  `json:"confidence,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
	Verification []string `json:"verification,omitempty"`
	PatchPath    string   `json:"patch_path,omitempty"`
	LogPath      string   `json:"log_path"`
	// Model and token counts come from the local usage adapter, never from the
	// model-controlled maintenance result. RunnerSeconds is host-measured.
	Model         string `json:"-"`
	InputTokens   int64  `json:"-"`
	OutputTokens  int64  `json:"-"`
	RunnerSeconds int64  `json:"-"`
}

// RunInput identifies one isolated agent execution and its local directories.
type RunInput struct {
	Profile         Profile
	Task            Task
	Workspace       string
	OutputDirectory string
	EvidenceName    string // Host-owned basename for this job or repair round.
	Iteration       int    // Zero for a classification job.
}

// Runner executes one task in an isolated runtime and returns only local outputs.
// Implementations must never give the agent GitHub credentials or a container socket.
type Runner interface {
	Run(context.Context, RunInput) (Result, error)
}
