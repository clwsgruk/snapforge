package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

var errInvalidDispatch = errors.New("workflow dispatch requires repository, workflow and ref")

// DispatchWorkflow triggers a fixed workflow on ref with explicitly constructed
// inputs. The caller owns the action allowlist and validates every input before
// calling this adapter; this method never selects a workflow from user text.
func (c *Client) DispatchWorkflow(ctx context.Context, repository, workflow, ref string, inputs map[string]string) error {
	if repository == "" || workflow == "" || ref == "" {
		return errInvalidDispatch
	}

	body := struct {
		Ref    string            `json:"ref"`
		Inputs map[string]string `json:"inputs,omitempty"`
	}{Ref: ref, Inputs: inputs}

	path := fmt.Sprintf("repos/%s/actions/workflows/%s/dispatches", repository, workflow)
	if err := c.Do(ctx, http.MethodPost, path, body); err != nil {
		return fmt.Errorf("dispatch %s on %s: %w", workflow, ref, err)
	}

	return nil
}

// RerunFailedJobs resumes a verified workflow run without repeating successful jobs.
func (c *Client) RerunFailedJobs(ctx context.Context, repository string, runID int64) error {
	path := fmt.Sprintf("repos/%s/actions/runs/%d/rerun-failed-jobs", repository, runID)
	if err := c.Do(ctx, http.MethodPost, path, nil); err != nil {
		return fmt.Errorf("rerun failed jobs of run %d: %w", runID, err)
	}

	return nil
}
