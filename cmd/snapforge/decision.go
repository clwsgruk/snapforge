package main

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/features/decision"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newDecisionCommand(dependencies workerDependencies) *cobra.Command {
	var options operatorCommandOptions

	command := &cobra.Command{
		Use:   "decision",
		Short: "Bind an operator decision to the current data-branch action",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if options.normalize {
				return normalizeDecision(dependencies, options)
			}

			return runDecision(command.Context(), dependencies, options)
		},
	}
	options.flags(command, operation.KindDecision)

	return command
}

func runDecision(ctx context.Context, dependencies workerDependencies, options operatorCommandOptions) error {
	client, err := dependencies.client()
	if err != nil {
		return err
	}

	dashboard, err := loadOperatorDashboard(ctx, client, options)
	if err != nil {
		return err
	}

	envelope, err := decision.Evaluate(dashboard, options.decisionRequest(dependencies.now))
	if err != nil {
		return fmt.Errorf("evaluate operator decision: %w", err)
	}

	encoded, err := encodeOperatorEnvelope(envelope)
	if err != nil {
		return err
	}

	return writeWorkerFile(options.outputPath, encoded)
}

func normalizeDecision(dependencies workerDependencies, options operatorCommandOptions) error {
	input, err := readOptionalWorkerFile(options.inputPath, operation.MaxEnvelopeBytes)
	if err != nil {
		input = nil
	}

	envelope, normalizeErr := operation.Normalize(input, options.expected(operation.KindDecision, dependencies.now))

	encoded, err := encodeOperatorEnvelope(envelope)
	if err != nil {
		return err
	}

	if err := writeWorkerFile(options.outputPath, encoded); err != nil {
		return err
	}

	if err := appendGitHubOutputs(options.githubOutput, map[string]string{
		"event-id": envelope.EventID, "outcome": string(envelope.Outcome), "request_id": envelope.RequestID, "action": options.action,
	}); err != nil {
		return err
	}

	// A malformed worker result is accounted for by the synthesized terminal
	// envelope; normalization succeeds so that envelope can be published.
	_ = normalizeErr

	return nil
}
