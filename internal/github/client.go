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
	errJobLogTooLarge = errors.New("GitHub job log exceeds the 64 MiB limit")
	errMissingToken   = errors.New("GitHub client requires an explicit auth token")
)

const (
	jobLogSizeLimit = 64 << 20
	defaultHost     = "github.com"
	defaultAPIHost  = "api.github.com"
)

// Client performs the GitHub operations required by the monitor.
type Client struct {
	rest    *api.RESTClient
	http    *http.Client
	baseURL string
	metrics *telemetry.Metrics
}

// Options configures a client authenticated by an explicit token.
// Host defaults to github.com. Transport replaces the network round tripper,
// for example to direct requests to a test server; authentication and default
// GitHub headers are still applied by go-gh.
type Options struct {
	AuthToken string
	Host      string
	Transport http.RoundTripper
	Metrics   *telemetry.Metrics
}

// NewWithToken returns a GitHub client authenticated only by options.AuthToken.
// It does not consult gh CLI configuration, environment tokens or keyrings.
func NewWithToken(options Options) (*Client, error) {
	if options.AuthToken == "" {
		return nil, errMissingToken
	}

	clientOptions := api.ClientOptions{
		AuthToken:    options.AuthToken,
		Host:         options.Host,
		Transport:    options.Transport,
		LogIgnoreEnv: true,
	}
	if clientOptions.Host == "" {
		clientOptions.Host = defaultHost
	}

	baseURL := "https://" + clientOptions.Host + "/api/v3/"
	if clientOptions.Host == defaultHost {
		// An explicit API host stops go-gh from reading api_host from gh configuration.
		clientOptions.APIHost = defaultAPIHost
		baseURL = "https://" + defaultAPIHost + "/"
	}

	if clientOptions.Transport == nil {
		// A nil transport would make go-gh read http_unix_socket from gh configuration.
		clientOptions.Transport = http.DefaultTransport
	}

	rest, err := api.NewRESTClient(clientOptions)
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub API client: %w", err)
	}

	httpClient, err := api.NewHTTPClient(clientOptions)
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub HTTP client: %w", err)
	}

	return &Client{rest: rest, http: httpClient, baseURL: baseURL, metrics: options.Metrics}, nil
}

// New returns a GitHub client authenticated from the gh CLI environment.
// Legacy callers use it; new commands use NewWithToken.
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
// Dynamic numeric fields use json.Number to retain exact source values.
func (c *Client) Get(ctx context.Context, path string, target any) error {
	started := time.Now()

	var response json.RawMessage

	err := c.rest.DoWithContext(ctx, http.MethodGet, path, nil, &response)
	if err == nil && len(response) != 0 {
		err = decodeJSONResponse(response, target)
	}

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
