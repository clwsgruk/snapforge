package collection

import (
	"context"
	"time"
)

// Options configure an observation collection run.
type Options struct {
	FailedLogLines          int
	FailedAnnotationLimit   int
	RunsPerRepository       int
	WorkflowRunsPerWorkflow int
}

// Gateway provides the GitHub reads required during collection.
type Gateway interface {
	Get(context.Context, string, any) error
	JobLog(context.Context, string, string) (string, error)
}

// Service collects observations from GitHub and Tokenator.
type Service struct {
	github Gateway
	now    func() time.Time
}

// New returns a collection service backed by GitHub.
func New(github Gateway) *Service {
	return &Service{github: github, now: time.Now}
}
