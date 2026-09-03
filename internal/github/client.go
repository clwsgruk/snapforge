// Package github adapts GitHub API and CLI operations for monitor features.
package github

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
)

const failedRunLogSizeLimit = 64 << 20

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

// FailedRunLog returns the log output for one workflow-run attempt.
func (c *Client) FailedRunLog(ctx context.Context, repository, runID, attempt string) (string, string, int, error) {
	started := time.Now()
	response, err := c.rest.RequestWithContext(ctx, http.MethodGet, failedRunLogPath(repository, runID, attempt), nil)
	if err != nil {
		c.metrics.GitHubFinished("failed-log", started, err)
		return "", "", 0, err
	}
	defer func() { _ = response.Body.Close() }() // The response has no reusable resources after this method returns.
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		err := fmt.Errorf("GitHub log archive returned HTTP %d", response.StatusCode)
		c.metrics.GitHubFinished("failed-log", started, err)
		return "", err.Error(), response.StatusCode, nil
	}
	output, err := failedRunLogContents(response.Body)
	c.metrics.GitHubFinished("failed-log", started, err)
	return output, "", 0, err
}

func failedRunLogPath(repository, runID, attempt string) string {
	return fmt.Sprintf("repos/%s/actions/runs/%s/attempts/%s/logs", repository, runID, attempt)
}

func failedRunLogContents(reader io.Reader) (string, error) {
	archive, err := io.ReadAll(io.LimitReader(reader, failedRunLogSizeLimit+1))
	if err != nil {
		return "", fmt.Errorf("read GitHub log archive: %w", err)
	}
	if len(archive) > failedRunLogSizeLimit {
		return "", errors.New("GitHub log archive exceeds the 64 MiB limit")
	}
	contents, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("open GitHub log archive: %w", err)
	}
	var output strings.Builder
	for _, file := range contents.File {
		if file.FileInfo().IsDir() {
			continue
		}
		entry, err := file.Open()
		if err != nil {
			return "", fmt.Errorf("open GitHub log %s: %w", file.Name, err)
		}
		remaining := int64(failedRunLogSizeLimit - output.Len())
		written, copyErr := io.Copy(&output, io.LimitReader(entry, remaining+1))
		closeErr := entry.Close()
		if err := errors.Join(copyErr, closeErr); err != nil {
			return "", fmt.Errorf("read GitHub log %s: %w", file.Name, err)
		}
		if written > remaining {
			return "", errors.New("expanded GitHub logs exceed the 64 MiB limit")
		}
		output.WriteByte('\n')
	}
	return output.String(), nil
}
