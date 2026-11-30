// Package agent defines provider-neutral maintenance-agent execution contracts.
package agent

import (
	"context"
	"time"
)

// Purpose describes why an agent is being delegated work.
type Purpose string

const (
	// Classify asks an agent to classify inconclusive evidence.
	Classify Purpose = "classify"
	// Remediate asks an agent to produce a repository patch.
	Remediate Purpose = "remediate"
)

// CredentialMount maps one host credential into an agent container read-only.
type CredentialMount struct {
	Source string `mapstructure:"source"`
	Target string `mapstructure:"target"`
}

// Profile selects an agent image, command, capabilities, and credential mounts.
type Profile struct {
	Name         string            `mapstructure:"name"`
	Image        string            `mapstructure:"image"`
	Command      []string          `mapstructure:"command"`
	Capabilities []Purpose         `mapstructure:"capabilities"`
	Credentials  []CredentialMount `mapstructure:"credentials"`
	Environment  map[string]string `mapstructure:"environment"`
	Network      string            `mapstructure:"network"`
	CPUs         string            `mapstructure:"cpus"`
	Memory       string            `mapstructure:"memory"`
	PIDs         int               `mapstructure:"pids"`
	Timeout      time.Duration     `mapstructure:"timeout"`
}

// Task is the compact, durable input to an agent delegation.
type Task struct {
	ExecutionID    string    `json:"execution_id"`
	Purpose        Purpose   `json:"purpose"`
	Repository     string    `json:"repository"`
	RepositoryRef  string    `json:"repository_ref"`
	BaseSHA        string    `json:"base_sha"`
	FailedHeadSHA  string    `json:"failed_head_sha,omitempty"`
	ContextRef     string    `json:"context_ref"`
	Context        []string  `json:"context,omitempty"`
	Guidance       string    `json:"guidance,omitempty"`
	OutputContract string    `json:"output_contract"`
	Feedback       *Feedback `json:"feedback,omitempty"`
}

// Feedback carries the preceding complete candidate and bounded validator
// diagnostics into a new attempt. PatchPath is host-only and is copied to
// /output/previous.patch; the provider cannot nominate a host path.
type Feedback struct {
	PatchPath   string   `json:"-"`
	Diagnostics []string `json:"diagnostics"`
}

// Commit describes one logical change for the authenticated harness to commit.
// Paths are exact repository-relative filenames, each assigned to only one commit.
type Commit struct {
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Paths   []string `json:"paths"`
}

// Result is the provider-neutral structured output from an agent attempt.
type Result struct {
	Status       string   `json:"status"`
	Summary      string   `json:"summary"`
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
}

// Runner executes one task in an isolated runtime and returns only local outputs.
// Implementations must never give the agent GitHub credentials or a container socket.
type Runner interface {
	Run(context.Context, RunInput) (Result, error)
}
