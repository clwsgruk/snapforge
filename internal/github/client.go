// Package github adapts GitHub API and CLI operations for monitor features.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	execx "github.com/clwsgruk/snapcrafters-monitor/internal/command"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

// Client performs the GitHub operations required by the monitor.
type Client struct {
	rest    *api.RESTClient
	metrics *telemetry.Metrics
}

// New returns an authenticated GitHub client.
func New(metrics ...*telemetry.Metrics) (*Client, error) {
	rest, err := api.DefaultRESTClient()
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub API client: %w", err)
	}
	c := &Client{rest: rest}
	if len(metrics) > 0 {
		c.metrics = metrics[0]
	}
	return c, nil
}

// Get decodes the GitHub REST resource at path into target.
func (c *Client) Get(ctx context.Context, path string, target any) error {
	started := time.Now()
	err := c.rest.DoWithContext(ctx, http.MethodGet, path, nil, target)
	c.metrics.GitHubFinished(http.MethodGet, started, err)
	return err
}

// Do performs a GitHub REST request and drains its response body.
func (c *Client) Do(ctx context.Context, method, path string, body any) error {
	var payload *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	} else {
		payload = bytes.NewReader(nil)
	}
	started := time.Now()
	response, err := c.rest.RequestWithContext(ctx, method, path, payload)
	if err == nil {
		_, copyErr := io.Copy(io.Discard, response.Body)
		closeErr := response.Body.Close()
		err = errors.Join(copyErr, closeErr)
	}
	c.metrics.GitHubFinished(method, started, err)
	return err
}

// FailedRunLog returns the failed-job log output for the current attempt of a workflow run.
func (c *Client) FailedRunLog(ctx context.Context, repository, runID, _ string) (string, string, int, error) {
	started := time.Now()
	result, err := execx.Execute(ctx, "gh", failedRunLogArguments(repository, runID), execx.Options{})
	metricErr := err
	if metricErr == nil && result.ExitCode != 0 {
		metricErr = fmt.Errorf("exit status %d", result.ExitCode)
	}
	c.metrics.GitHubFinished("failed-log", started, metricErr)
	return result.Stdout, result.Stderr, result.ExitCode, err
}

func failedRunLogArguments(repository, runID string) []string {
	return []string{"run", "view", runID, "--repo", repository, "--log-failed"}
}
