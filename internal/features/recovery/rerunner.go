// Package recovery performs guarded transient-failure recovery actions.
package recovery

import (
	"context"
	"errors"
	"fmt"
)

var (
	errInvalidRerunInput = errors.New("rerun requires GitHub, repository, run, attempt, and head SHA")
	errChangedRunHead    = errors.New("workflow run head SHA changed")
	errChangedRunAttempt = errors.New("workflow run is no longer the observed failed attempt")
)

// GitHub provides workflow-run reads and writes used by recovery.
type GitHub interface {
	Get(context.Context, string, any) error
	Do(context.Context, string, string, any) error
}

// RerunInput binds one recovery attempt to an observed workflow attempt and revision.
type RerunInput struct {
	Repository   string `json:"repository"`
	RunID        int64  `json:"run_id"`
	RunAttempt   int    `json:"run_attempt"`
	HeadSHA      string `json:"head_sha"`
	AllowTimeout bool   `json:"allow_timeout,omitempty"`
}

// RerunResult describes whether a rerun was requested or already observed.
type RerunResult struct {
	RunID             int64  `json:"run_id"`
	RunURL            string `json:"run_url"`
	TriggeringAttempt int    `json:"triggering_attempt"`
	Requested         bool   `json:"requested"`
	CurrentAttempt    int    `json:"current_attempt"`
}

// Rerunner requests exactly one failed-job rerun and detects a prior request after recovery.
type Rerunner struct{ github GitHub }

// New returns a guarded GitHub Actions rerunner.
func New(github GitHub) *Rerunner { return &Rerunner{github: github} }

// RerunFailedJobs requests a rerun unless GitHub already exposes a later
// attempt or the observed failure has since been cancelled without an
// authoritative timeout classification.
func (r *Rerunner) RerunFailedJobs(ctx context.Context, input RerunInput) (RerunResult, error) {
	return r.rerun(ctx, input, false)
}

// RerunWorkflow explicitly reruns all jobs in a completed failed or cancelled
// workflow. It retains the revision and attempt guards but permits an operator
// to override the automatic policy's failure-only conclusion check.
func (r *Rerunner) RerunWorkflow(ctx context.Context, input RerunInput) (RerunResult, error) {
	return r.rerun(ctx, input, true)
}

func (r *Rerunner) rerun(ctx context.Context, input RerunInput, override bool) (RerunResult, error) {
	if r.github == nil || input.Repository == "" || input.RunID <= 0 || input.RunAttempt <= 0 || input.HeadSHA == "" {
		return RerunResult{}, errInvalidRerunInput
	}

	var current struct {
		Attempt    int    `json:"run_attempt"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}

	path := fmt.Sprintf("repos/%s/actions/runs/%d", input.Repository, input.RunID)

	getErr := r.github.Get(ctx, path, &current)
	if getErr != nil {
		return RerunResult{}, fmt.Errorf("revalidate workflow run: %w", getErr)
	}

	if current.HeadSHA != input.HeadSHA {
		return RerunResult{}, errChangedRunHead
	}

	result := RerunResult{
		RunID: input.RunID, RunURL: fmt.Sprintf("https://github.com/%s/actions/runs/%d", input.Repository, input.RunID),
		TriggeringAttempt: input.RunAttempt, CurrentAttempt: current.Attempt,
	}
	if current.Attempt > input.RunAttempt {
		return result, nil
	}

	if !override && !input.AllowTimeout && current.Attempt == input.RunAttempt && current.Status == "completed" && current.Conclusion == "cancelled" {
		return result, nil
	}

	validConclusion := current.Conclusion == "failure" ||
		((override || input.AllowTimeout) && current.Conclusion == "cancelled") ||
		(input.AllowTimeout && current.Conclusion == "timed_out")
	if current.Attempt != input.RunAttempt || current.Status != "completed" || !validConclusion {
		return RerunResult{}, fmt.Errorf("%w: attempt=%d status=%s conclusion=%s", errChangedRunAttempt, current.Attempt, current.Status, current.Conclusion)
	}

	action := "rerun-failed-jobs"
	if override {
		action = "rerun"
	}

	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d/%s", input.Repository, input.RunID, action)

	doErr := r.github.Do(ctx, "POST", endpoint, nil)
	if doErr != nil {
		return RerunResult{}, fmt.Errorf("request failed-job rerun: %w", doErr)
	}

	result.Requested = true

	return result, nil
}
