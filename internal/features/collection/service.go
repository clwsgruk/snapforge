package collection

import (
	"context"
	"time"
)

// Options configure an observation collection run.
type Options struct {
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
	JobLog(context.Context, string, string) (string, error)
}

// Store persists inventory and immutable observations, then publishes their latest reference.
// Implementations must return failures without claiming that publication succeeded.
type Store interface {
	SaveDocument(context.Context, string, string, any) (string, error)
	CreateDocument(context.Context, string, string, any) (string, error)
	CacheDocument(context.Context, string, string, string) error
}

// Service collects observations from GitHub and Tokenator.
type Service struct {
	github Gateway
	store  Store
	now    func() time.Time
}

// New returns a collection service backed by github and the supplied persistence.
func New(github Gateway, store Store) *Service {
	return &Service{github: github, store: store, now: time.Now}
}
