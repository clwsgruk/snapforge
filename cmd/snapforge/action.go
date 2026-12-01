package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

const (
	actionRequestSchema   = "snapforge-action-request-v1"
	maxActionRequestBytes = 64 << 10
	operatorWorkflow      = "decision.yml"
)

var errActionRequest = errors.New("invalid action request")

type actionRequest struct {
	SchemaVersion   string            `json:"schema_version"`
	OperationID     string            `json:"operation_id"`
	RequestID       string            `json:"request_id"`
	Action          operation.Action  `json:"action"`
	SubjectID       string            `json:"subject_id"`
	ExpectedBinding string            `json:"expected_binding"`
	Guidance        string            `json:"guidance,omitempty"`
	Actor           string            `json:"actor"`
	Subject         operation.Subject `json:"subject"`
	Lineage         operation.Lineage `json:"lineage"`
}

func decodeActionRequest(data []byte, kind operation.Kind) (actionRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var request actionRequest
	if err := decoder.Decode(&request); err != nil {
		return actionRequest{}, fmt.Errorf("%w: decode JSON: %w", errActionRequest, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return actionRequest{}, fmt.Errorf("%w: must contain one JSON value", errActionRequest)
	}

	if request.SchemaVersion != actionRequestSchema {
		return actionRequest{}, fmt.Errorf("%w: unsupported schema_version", errActionRequest)
	}

	id, err := operation.IDForRequest(kind, request.RequestID)

	intent := operation.NewIntent(request.Action, request.SubjectID, request.ExpectedBinding, request.Guidance)
	if err != nil || request.OperationID != id || intent.Validate(kind) != nil ||
		!operation.IsDiagnostic(request.Guidance) || !operation.ValidOperator(request.Actor) ||
		!operation.ValidRepository(request.Subject.Repository) {
		return actionRequest{}, fmt.Errorf("%w: operation, intent, actor, or target repository", errActionRequest)
	}

	for _, value := range []string{
		request.Subject.FindingID, request.Subject.ProposalID, request.Subject.ActionID,
		request.Lineage.ParentOperationID, request.Lineage.RetryOf,
	} {
		if value != "" && !operation.ValidIdentifier(value) {
			return actionRequest{}, fmt.Errorf("%w: subject or lineage identifier", errActionRequest)
		}
	}

	return request, nil
}

func (r actionRequest) populate(o *operatorCommandOptions) {
	o.operationID = r.OperationID
	o.requestID = r.RequestID
	o.action = string(r.Action)
	o.subjectID = r.SubjectID
	o.expectedBinding = r.ExpectedBinding
	o.guidance = r.Guidance
	o.actor = r.Actor
	o.repository = r.Subject.Repository
	o.findingID = r.Subject.FindingID
	o.proposalID = r.Subject.ProposalID
	o.actionID = r.Subject.ActionID
	o.parentID = r.Lineage.ParentOperationID
	o.retryOf = r.Lineage.RetryOf
}

func newActionCommand(dependencies workerDependencies) *cobra.Command {
	command := newCommandGroup("action", "Decide or apply a bound dashboard action")
	command.AddCommand(
		newOperatorActionCommand(dependencies, operation.KindDecision, false),
		newOperatorActionCommand(dependencies, operation.KindApply, false),
		newOperatorActionCommand(dependencies, operation.KindDecision, true),
		newOperatorActionCommand(dependencies, operation.KindApply, true),
		newAutomaticActionCommand(dependencies, "admit-automatic", "Check a published automatic effect reservation", true, false),
		newAutomaticActionCommand(dependencies, "apply-automatic", "Perform an admitted automatic effect", false, false),
		newAutomaticActionCommand(dependencies, "reconcile-automatic", "Read existing evidence for an automatic effect", false, true),
	)

	return command
}

func newOperatorActionCommand(dependencies workerDependencies, kind operation.Kind, normalize bool) *cobra.Command {
	var options operatorCommandOptions

	var actions *actionsContext

	var requestPath, workDir string

	use, short := "decide", "Evaluate a bound operator decision"
	if kind == operation.KindApply {
		use, short = "apply", "Perform one bound and credential-gated target effect"
	}

	if normalize {
		use, short = "normalize-"+string(kind), "Normalize a prior "+string(kind)+" result"
	}

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			data, err := workerprocess.ReadFile(requestPath, maxActionRequestBytes)
			if err != nil {
				return fmt.Errorf("read action request: %w", err)
			}

			request, err := decodeActionRequest(data, kind)
			if err != nil {
				return err
			}

			request.populate(&options)

			run, err := actions.run(command)
			if err != nil {
				return err
			}

			if err := options.setActionRun(run, kind); err != nil {
				return err
			}

			if !command.Flags().Changed("output") {
				name := "envelope-raw.json"
				if normalize {
					name = "envelope.json"
				}

				options.outputPath = filepath.Join(workDir, name)
			}

			if normalize {
				if !command.Flags().Changed("input") {
					options.inputPath = filepath.Join(workDir, "envelope-raw.json")
				}

				options.githubOutput = githubOutputPath(command, options.githubOutput)
				if kind == operation.KindApply {
					return normalizeApply(dependencies, options)
				}

				return normalizeDecision(dependencies, options)
			}

			if kind == operation.KindApply {
				return runApply(command.Context(), dependencies, options)
			}

			return runDecision(command.Context(), dependencies, options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&requestPath, "request", "", "Versioned operator action request")
	flags.StringVar(&workDir, "work-dir", ".", "Directory for the raw and normalized envelopes")
	flags.StringVar(&options.outputPath, "output", "", "Override the envelope output path")

	actions = bindRunFlags(command, operatorWorkflow, "clwsgruk/snapforge", 1)

	if normalize {
		flags.StringVar(&options.inputPath, "input", "", "Override the raw envelope input path")
		flags.StringVar(&options.githubOutput, "github-output", "", "Override the Actions step output path")
		flags.StringVar(&options.stepOutcome, "step-outcome", "", "Observed Actions worker step outcome")
	} else {
		flags.StringVar(&options.controller, "controller-repository", "clwsgruk/snapforge", "Controller repository containing the data branch")
		flags.StringVar(&options.stateRef, "state-ref", "refs/heads/data", "Publisher-owned data ref")
	}

	requireFlags(command, "request")

	return command
}

func (o *operatorCommandOptions) setActionRun(run operation.Run, kind operation.Kind) error {
	// Reusable apply reports the caller workflow. Local replays may identify a
	// historical standalone apply workflow explicitly.
	if run.Workflow != operatorWorkflow && (kind != operation.KindApply || run.Workflow != "apply.yml") {
		return fmt.Errorf("%w: invalid producer workflow", errActionRequest)
	}

	o.runRepository = run.Repository
	o.workflow = run.Workflow
	o.runID = run.ID
	o.runAttempt = run.Attempt
	o.jobID = run.JobID

	return nil
}
