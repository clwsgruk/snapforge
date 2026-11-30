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

	"github.com/cli/go-gh/v2/pkg/api"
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
}

// Options configures a client authenticated by an explicit token.
// Host defaults to github.com. Transport replaces the network round tripper,
// for example to direct requests to a test server; authentication and default
// GitHub headers are still applied by go-gh.
type Options struct {
	AuthToken string
	Host      string
	Transport http.RoundTripper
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

	return &Client{rest: rest, http: httpClient, baseURL: baseURL}, nil
}

// Get decodes the GitHub REST resource at path into target.
// Dynamic numeric fields use json.Number to retain exact source values.
func (c *Client) Get(ctx context.Context, path string, target any) error {
	var response json.RawMessage

	err := c.rest.DoWithContext(ctx, http.MethodGet, path, nil, &response)
	if err == nil && len(response) != 0 {
		err = decodeJSONResponse(response, target)
	}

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

	response, err := c.rest.RequestWithContext(ctx, method, path, payload)
	if err == nil {
		_, copyErr := io.Copy(io.Discard, response.Body)
		closeErr := response.Body.Close()
		err = errors.Join(copyErr, closeErr)
	}

	return err
}

// JobLog returns bounded plain-text logs for an immutable GitHub job ID.
// Callers select failed jobs from the exact observed workflow attempt.
func (c *Client) JobLog(ctx context.Context, repository, jobID string) (string, error) {
	response, err := c.rest.RequestWithContext(ctx, http.MethodGet, jobLogPath(repository, jobID), nil)
	if err != nil {
		return "", err
	}

	defer func() { _ = response.Body.Close() }() // The response has no reusable resources after this method returns.

	return jobLogContents(response.Body)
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
