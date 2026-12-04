package triage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errMissingClassifierRunner = errors.New("agent classifier runner is required")
	errClassifierCheckout      = errors.New("classification checkout setup failed")
	errClassifierOutput        = errors.New("classification output setup failed")
	errInvalidAgentDisposition = errors.New("agent returned an invalid classification disposition")
	// ErrProviderRefusal marks a typed provider refusal for agent classification.
	ErrProviderRefusal = errors.New("classification provider refused the task")
	// ErrProviderUnavailable marks a typed provider service or transport failure.
	ErrProviderUnavailable = errors.New("classification provider is unavailable")
)

// AgentClassifier delegates ambiguous findings to the read-only OpenCode agent.
type AgentClassifier struct {
	Runner        agent.Runner
	Profile       agent.Profile
	WorkspaceRoot string
	OutputRoot    string
	// PrepareWorkspace optionally populates the job-specific read-only checkout.
	PrepareWorkspace func(ctx context.Context, repository, sha, directory string) error
}

// ID returns the published OpenCode classifier identity.
func (AgentClassifier) ID() string { return operation.ClassifierAgentID }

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

	if a.PrepareWorkspace != nil {
		if err := a.PrepareWorkspace(ctx, input.Finding.Repository, input.BaseSHA, workspace); err != nil {
			return Signal{}, errors.Join(errClassifierCheckout, err)
		}

		if err := os.MkdirAll(output, 0o700); err != nil {
			return Signal{}, errors.Join(errClassifierOutput, err)
		}
	}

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
			OutputContract: agent.MaintenanceResultContract,
		},
		EvidenceName:    "job-" + input.JobID,
		Workspace:       workspace,
		OutputDirectory: output,
	})
	if err != nil {
		return Signal{}, err
	}

	switch result.Status {
	case agent.ResultProviderRefusal:
		return Signal{}, ErrProviderRefusal
	case agent.ResultProviderUnavailable:
		return Signal{}, ErrProviderUnavailable
	}

	disposition := observation.Disposition(result.Disposition)
	if disposition != observation.Transient && disposition != observation.NonTransient && disposition != observation.Blocked && disposition != observation.Unknown {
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

// ClassifierFailureStage returns only fixed diagnostic labels.
func ClassifierFailureStage(err error) string {
	switch {
	case errors.Is(err, errClassifierCheckout):
		return "agent-checkout"
	case errors.Is(err, errClassifierOutput):
		return "agent-output-setup"
	case errors.Is(err, errInvalidAgentDisposition):
		return "agent-disposition"
	default:
		return agent.FailureStage(err)
	}
}
