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

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
)

// Client calls a dedicated runner over a local Unix socket.
type Client struct {
	http *http.Client
}

// NewClient returns a runner client that has no TCP transport.
func NewClient(socket string) (*Client, error) {
	if socket == "" {
		return nil, errors.New("runner socket is required")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &Client{http: &http.Client{Transport: transport}}, nil
}

// Run implements agent.Runner while sending only a profile name across the process boundary.
func (c *Client) Run(ctx context.Context, profile agent.Profile, task agent.Task, workspace, output string) (agent.Result, error) {
	var result agent.Result
	err := c.post(ctx, "/v1/agent", agentRequest{Profile: profile.Name, Task: task, Workspace: workspace, Output: output}, &result)
	return result, err
}

// RunCommand executes a whitelisted validation command on the dedicated runner.
func (c *Client) RunCommand(ctx context.Context, name string, arguments []string, directory, logPath string) (int, time.Duration, error) {
	var result commandResult
	err := c.post(ctx, "/v1/command", commandRequest{Name: name, Arguments: arguments, Directory: directory, LogPath: logPath}, &result)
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
		return fmt.Errorf("maintenance runner returned %s: %s", response.Status, failure.Error)
	}
	return json.NewDecoder(response.Body).Decode(output)
}

type agentRequest struct {
	Profile   string     `json:"profile"`
	Task      agent.Task `json:"task"`
	Workspace string     `json:"workspace"`
	Output    string     `json:"output"`
}

type commandRequest struct {
	Name      string   `json:"name"`
	Arguments []string `json:"arguments"`
	Directory string   `json:"directory"`
	LogPath   string   `json:"log_path"`
}

type commandResult struct {
	ExitCode   int   `json:"exit_code"`
	DurationMS int64 `json:"duration_ms"`
}
