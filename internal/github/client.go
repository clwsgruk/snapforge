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

type Client struct {
	rest    *api.RESTClient
	metrics *telemetry.Metrics
}

func New(metrics ...*telemetry.Metrics) (*Client, error) {
	rest, err := api.DefaultRESTClient()
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub API client: %w", err)
	}
	client := &Client{rest: rest}
	if len(metrics) > 0 {
		client.metrics = metrics[0]
	}
	return client, nil
}

func (client *Client) Get(ctx context.Context, path string, target any) error {
	started := time.Now()
	err := client.rest.DoWithContext(ctx, http.MethodGet, path, nil, target)
	client.metrics.GitHubFinished(http.MethodGet, started, err)
	return err
}

func (client *Client) Do(ctx context.Context, method, path string, body any) error {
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
	response, err := client.rest.RequestWithContext(ctx, method, path, payload)
	if err == nil {
		_, copyErr := io.Copy(io.Discard, response.Body)
		closeErr := response.Body.Close()
		err = errors.Join(copyErr, closeErr)
	}
	client.metrics.GitHubFinished(method, started, err)
	return err
}

func (client *Client) FailedRunLog(ctx context.Context, repository, runID, attempt string) (string, string, int, error) {
	started := time.Now()
	result, err := execx.Execute(ctx, "gh", []string{"run", "view", runID, "--repo", repository, "--attempt", attempt, "--log-failed"}, execx.Options{})
	metricErr := err
	if metricErr == nil && result.ExitCode != 0 {
		metricErr = fmt.Errorf("exit status %d", result.ExitCode)
	}
	client.metrics.GitHubFinished("failed-log", started, metricErr)
	return result.Stdout, result.Stderr, result.ExitCode, err
}
