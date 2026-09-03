// Package recovery performs guarded transient-failure recovery actions.
package recovery

import (
	"context"
	"errors"
	"fmt"
)

// GitHub provides workflow-run reads and writes used by recovery.
type GitHub interface {
	Get(context.Context, string, any) error
	Do(context.Context, string, string, any) error
}

// RerunInput binds one recovery attempt to an observed workflow attempt and revision.
type RerunInput struct {
	Repository string `json:"repository"`
	RunID      int64  `json:"run_id"`
	RunAttempt int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
}

// RerunResult describes whether a rerun was requested or already observed.
type RerunResult struct {
	Requested      bool `json:"requested"`
	CurrentAttempt int  `json:"current_attempt"`
}

// Rerunner requests exactly one failed-job rerun and detects a prior request after recovery.
type Rerunner struct{ github GitHub }

// NewRerunner returns a guarded GitHub Actions rerunner.
func NewRerunner(github GitHub) *Rerunner { return &Rerunner{github: github} }

// RerunFailedJobs requests a rerun unless GitHub already exposes a later attempt.
func (r *Rerunner) RerunFailedJobs(ctx context.Context, input RerunInput) (RerunResult, error) {
	if r.github == nil || input.Repository == "" || input.RunID <= 0 || input.RunAttempt <= 0 || input.HeadSHA == "" {
		return RerunResult{}, errors.New("rerun requires GitHub, repository, run, attempt, and head SHA")
	}
	var current struct {
		Attempt    int    `json:"run_attempt"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}
	path := fmt.Sprintf("repos/%s/actions/runs/%d", input.Repository, input.RunID)
	if err := r.github.Get(ctx, path, &current); err != nil {
		return RerunResult{}, fmt.Errorf("revalidate workflow run: %w", err)
	}
	if current.HeadSHA != input.HeadSHA {
		return RerunResult{}, errors.New("workflow run head SHA changed")
	}
	if current.Attempt > input.RunAttempt {
		return RerunResult{CurrentAttempt: current.Attempt}, nil
	}
	if current.Attempt != input.RunAttempt || current.Status != "completed" || current.Conclusion != "failure" {
		return RerunResult{}, fmt.Errorf("workflow run is no longer the observed failed attempt: attempt=%d status=%s conclusion=%s", current.Attempt, current.Status, current.Conclusion)
	}
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/rerun-failed-jobs", input.Repository, input.RunID)
	if err := r.github.Do(ctx, "POST", endpoint, nil); err != nil {
		return RerunResult{}, fmt.Errorf("request failed-job rerun: %w", err)
	}
	return RerunResult{Requested: true, CurrentAttempt: current.Attempt}, nil
}
