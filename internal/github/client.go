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
	"github.com/clwsgruk/snapforge/internal/telemetry"
)

var (
	errJobLogHTTPStatus = errors.New("GitHub job log returned HTTP")
	errJobLogTooLarge   = errors.New("GitHub job log exceeds the 64 MiB limit")
)

const jobLogSizeLimit = 64 << 20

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

// JobLog returns bounded plain-text logs for an immutable GitHub job ID.
// Callers select failed jobs from the exact observed workflow attempt.
func (c *Client) JobLog(ctx context.Context, repository, jobID string) (string, error) {
	started := time.Now()

	response, err := c.rest.RequestWithContext(ctx, http.MethodGet, jobLogPath(repository, jobID), nil)
	if err != nil {
		c.metrics.GitHubFinished("failed-log", started, err)

		return "", err
	}

	defer func() { _ = response.Body.Close() }() // The response has no reusable resources after this method returns.

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		err := fmt.Errorf("%w %d", errJobLogHTTPStatus, response.StatusCode)
		c.metrics.GitHubFinished("failed-log", started, err)

		return "", err
	}

	output, err := jobLogContents(response.Body)
	c.metrics.GitHubFinished("failed-log", started, err)

	return output, err
}

func jobLogPath(repository, jobID string) string {
	return fmt.Sprintf("repos/%s/actions/jobs/%s/logs", repository, jobID)
}

func jobLogContents(reader io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(reader, jobLogSizeLimit+1))
	if err != nil {
		return "", fmt.Errorf("read GitHub job log: %w", err)
	}

	if len(data) > jobLogSizeLimit {
		return "", errJobLogTooLarge
	}

	return string(data), nil
}
