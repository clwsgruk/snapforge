package triage

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

// AgentClassifier delegates ambiguous findings through a provider-neutral profile.
type AgentClassifier struct {
	Runner        agent.Runner
	Profile       agent.Profile
	WorkspaceRoot string
	OutputRoot    string
}

// ID returns the stable registry identity for the selected profile.
func (a AgentClassifier) ID() string { return "agent:" + a.Profile.Name }

// Classify runs the agent only after deterministic classifiers abstain or return weak signals.
func (a AgentClassifier) Classify(ctx context.Context, input Input) (Signal, error) {
	if a.Runner == nil {
		return Signal{}, errors.New("agent classifier runner is required")
	}
	executionID := input.Finding.ID + "-classification"
	workspace := filepath.Join(a.WorkspaceRoot, executionID)
	output := filepath.Join(a.OutputRoot, executionID)
	if err := os.MkdirAll(workspace, 0o770); err != nil {
		return Signal{}, err
	}
	if err := os.Chmod(workspace, 0o770); err != nil {
		return Signal{}, err
	}
	if err := os.MkdirAll(output, 0o770); err != nil {
		return Signal{}, err
	}
	if err := os.Chmod(output, 0o770); err != nil {
		return Signal{}, err
	}
	result, err := a.Runner.Run(ctx, a.Profile, agent.Task{
		ExecutionID: executionID, Purpose: agent.Classify, Repository: input.Finding.Repository,
		RepositoryRef: workspace, BaseSHA: input.BaseSHA, ContextRef: input.Finding.ObservationRef,
		Context: append([]string{input.Finding.Summary}, input.Lines...), OutputContract: "maintenance-classification-v1",
	}, workspace, output)
	if err != nil {
		return Signal{}, err
	}
	disposition := harness.Disposition(result.Disposition)
	if disposition != harness.Transient && disposition != harness.NonTransient && disposition != harness.Unknown {
		return Signal{}, errors.New("agent returned an invalid classification disposition")
	}
	return Signal{ClassifierID: a.ID(), Matched: true, Disposition: disposition, Confidence: result.Confidence,
		Summary: result.Summary, Evidence: result.Evidence}, nil
}
