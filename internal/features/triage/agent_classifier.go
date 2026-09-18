package triage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/harness"
)

var (
	errMissingClassifierRunner = errors.New("agent classifier runner is required")
	errInvalidAgentDisposition = errors.New("agent returned an invalid classification disposition")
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
		return Signal{}, errMissingClassifierRunner
	}

	identityParts := []string{
		PolicyRevision,
		input.Finding.ID,
		input.Finding.ObservationRef,
		input.JobID,
		input.BaseSHA,
	}
	identity := sha256.Sum256([]byte(strings.Join(identityParts, "\x00")))
	executionID := input.Finding.ID + "-classification-" + hex.EncodeToString(identity[:12])
	workspace := filepath.Join(a.WorkspaceRoot, executionID)
	output := filepath.Join(a.OutputRoot, executionID)

	evidence := []string{
		input.Finding.Summary,
		fmt.Sprintf("Failed job %s: %s", input.JobID, input.JobName),
	}
	evidence = append(evidence, agentEvidence(input)...)

	result, err := a.Runner.Run(ctx, agent.RunInput{
		Profile: a.Profile,
		Task: agent.Task{
			ExecutionID:    executionID,
			Purpose:        agent.Classify,
			Repository:     input.Finding.Repository,
			RepositoryRef:  workspace,
			BaseSHA:        input.BaseSHA,
			ContextRef:     input.Finding.ObservationRef,
			Context:        evidence,
			OutputContract: "maintenance-classification-v1",
		},
		Workspace:       workspace,
		OutputDirectory: output,
	})
	if err != nil {
		return Signal{}, err
	}

	disposition := harness.Disposition(result.Disposition)
	if disposition != harness.Transient && disposition != harness.NonTransient && disposition != harness.Blocked && disposition != harness.Unknown {
		return Signal{}, errInvalidAgentDisposition
	}

	return Signal{
		ClassifierID: a.ID(),
		Matched:      true,
		Disposition:  disposition,
		Confidence:   result.Confidence,
		Summary:      result.Summary,
		Evidence:     result.Evidence,
	}, nil
}
