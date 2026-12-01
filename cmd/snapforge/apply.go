package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var errTargetCapability = errors.New("target GitHub client does not support guarded effects")

func newApplyCommand(dependencies workerDependencies) *cobra.Command {
	var options operatorCommandOptions

	command := &cobra.Command{
		Use:   "apply",
		Short: "Perform one bound and credential-gated target effect",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if options.normalize {
				return normalizeApply(dependencies, options)
			}

			return runApply(command.Context(), dependencies, options)
		},
	}
	options.flags(command, operation.KindApply)

	return command
}

func runApply(ctx context.Context, dependencies workerDependencies, options operatorCommandOptions) error {
	client, err := dependencies.client()
	if err != nil {
		return err
	}

	dashboard, err := loadOperatorDashboard(ctx, client, options)
	if err != nil {
		return err
	}

	request := action.Request{
		OperationID: options.operationID, RequestID: options.requestID, Action: operation.Action(options.action),
		SubjectID: options.subjectID, ExpectedBinding: options.expectedBinding, Actor: options.actor,
		Subject: options.subject(), Lineage: options.lineage(), Run: options.run(), OccurredAt: dependencies.now().UTC(),
	}

	var target action.GitHub

	var pullRequests action.PullRequestSubmitter

	if os.Getenv("SNAPFORGE_TARGET_PAT") != "" {
		targetClient, err := dependencies.clientWithToken(os.Getenv("SNAPFORGE_TARGET_PAT"))
		if err != nil {
			return err
		}

		var ok bool

		target, ok = targetClient.(action.GitHub)
		if !ok {
			return errTargetCapability
		}

		pullRequests = action.GitHubPullRequests{BeforeSubmit: func(ctx context.Context) error {
			latest, err := loadOperatorDashboard(ctx, client, options)
			if err != nil {
				return err
			}

			return action.RecheckApprovalForWrite(latest, request, dependencies.now())
		}}
	}

	envelope, err := action.Execute(ctx, dashboard, request, action.Dependencies{GitHub: target, PullRequests: pullRequests})
	if err != nil {
		return fmt.Errorf("execute guarded apply: %w", err)
	}

	encoded, err := encodeOperatorEnvelope(envelope)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(options.outputPath, encoded)
}

func normalizeApply(dependencies workerDependencies, options operatorCommandOptions) error {
	input, err := workerprocess.ReadOptionalFile(options.inputPath, operation.MaxEnvelopeBytes)
	if err != nil {
		input = nil
	}

	envelope, err := operation.Normalize(input, options.expected(operation.KindApply, dependencies.now))
	if err != nil {
		return fmt.Errorf("apply result requires reconciliation: %w", err)
	}

	encoded, err := encodeOperatorEnvelope(envelope)
	if err != nil {
		return err
	}

	if err := workerprocess.WriteFile(options.outputPath, encoded); err != nil {
		return err
	}

	if err := workerprocess.AppendGitHubOutputs(options.githubOutput, map[string]string{
		"event-id": envelope.EventID, "outcome": string(envelope.Outcome), "request_id": envelope.RequestID, "action": options.action,
	}); err != nil {
		return err
	}

	return nil
}
