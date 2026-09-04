package collection

import (
	"context"
	"time"
)

// Options configure an observation collection run.
type Options struct {
	StateDir                string
	TokenatorRepository     string
	TokenatorPath           string
	FailedLogLines          int
	FailedAnnotationLimit   int
	RunsPerRepository       int
	WorkflowRunsPerWorkflow int
	RepositoryConcurrency   int
	DryRun                  bool
}

// Gateway provides the GitHub reads required during collection.
type Gateway interface {
	Get(context.Context, string, any) error
	FailedRunLog(context.Context, string, string, string) (stdout, stderr string, exitCode int, err error)
}

// Service collects observations from GitHub and Tokenator.
type Service struct {
	github Gateway
	now    func() time.Time
}

// New returns a collection service backed by github.
func New(github Gateway) *Service { return &Service{github: github, now: time.Now} }
