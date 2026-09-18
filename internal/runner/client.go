// Package runner provides the local Unix-socket boundary to privileged build and agent tooling.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
)

var (
	errMissingSocket  = errors.New("runner socket is required")
	errRunnerResponse = errors.New("maintenance runner request failed")
)

// Client calls a dedicated runner over a local Unix socket.
type Client struct {
	http    *http.Client
	options func(string) (agent.RuntimeOptions, error)
}

// WithRuntimeOptions returns a client that resolves tuning immediately before
// each request. The provider must be safe for concurrent calls.
func (c *Client) WithRuntimeOptions(provider func(string) (agent.RuntimeOptions, error)) *Client {
	return &Client{http: c.http, options: provider}
}

// New returns a runner client that has no TCP transport.
func New(socket string) (*Client, error) {
	if socket == "" {
		return nil, errMissingSocket
	}

	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}

	return &Client{http: &http.Client{Transport: transport}}, nil
}

// Run sends a host-owned profile name and optional validated runtime tuning.
func (c *Client) Run(ctx context.Context, input agent.RunInput) (agent.Result, error) {
	var result agent.Result

	request := agentRequest{
		Profile: input.Profile.Name, Task: input.Task, Workspace: input.Workspace, Output: input.OutputDirectory,
	}
	if c.options != nil {
		options, err := c.options(input.Profile.Name)
		if err != nil {
			return result, err
		}

		validateErr := options.Validate()
		if validateErr != nil {
			return result, validateErr
		}

		request.Options = &options
	}

	err := c.post(ctx, "/v1/agent", request, &result)

	return result, err
}

// Command identifies one whitelisted command execution and its local paths.
type Command struct {
	Name      string   `json:"name"`
	Arguments []string `json:"arguments"`
	Directory string   `json:"directory"`
	LogPath   string   `json:"log_path"`
}

// RunCommand executes a whitelisted validation command on the dedicated runner.
func (c *Client) RunCommand(ctx context.Context, command Command) (int, time.Duration, error) {
	var result commandResult

	err := c.post(ctx, "/v1/command", command, &result)

	return result.ExitCode, time.Duration(result.DurationMS) * time.Millisecond, err
}

func (c *Client) post(ctx context.Context, path string, input, output any) error {
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runner"+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}

	request.Header.Set("Content-Type", "application/json")

	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("call maintenance runner: %w", err)
	}

	defer func() { _ = response.Body.Close() }() // The response has been fully decoded before return.

	if response.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}

		_ = json.NewDecoder(response.Body).Decode(&failure) // A generic status error remains useful if decoding fails.

		return fmt.Errorf("%w: %s: %s", errRunnerResponse, response.Status, failure.Error)
	}

	return json.NewDecoder(response.Body).Decode(output)
}

type agentRequest struct {
	Options   *agent.RuntimeOptions `json:"options,omitempty"`
	Profile   string                `json:"profile"`
	Task      agent.Task            `json:"task"`
	Workspace string                `json:"workspace"`
	Output    string                `json:"output"`
}

type commandResult struct {
	ExitCode   int   `json:"exit_code"`
	DurationMS int64 `json:"duration_ms"`
}
