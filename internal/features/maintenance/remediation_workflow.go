package maintenance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errInvalidRemediationInput  = errors.New("remediation requires one repository and a non-transient classification")
	errWritesDisabled           = errors.New("GitHub writes are disabled")
	errProposalDecisionMismatch = errors.New("received a decision for a different remediation proposal")
)

type remediationInput struct {
	Finding            harness.Finding        `json:"finding"`
	Classification     harness.Classification `json:"classification"`
	Guidance           string                 `json:"guidance,omitempty"`
	Attempt            int                    `json:"attempt"`
	RequiredValidators []string               `json:"required_validators"`
	WorkflowPath       string                 `json:"workflow_path"`
}

type remediationResult struct {
	ProposalID     string `json:"proposal_id,omitempty"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
	Outcome        string `json:"outcome"`
}

type remediationAdmission struct {
	ProposalID string                 `json:"proposal_id,omitempty"`
	Status     harness.ProposalStatus `json:"status,omitempty"`
}

type remediationBase struct{ Branch, SHA string }

type agentArtifactRecords struct{ Patch, Log artifact.Record }

type agentAttemptInput struct {
	remediationInput
	ParentExecutionID string `json:"parent_execution_id"`
	BaseSHA           string `json:"base_sha"`
}

type validationInput struct {
	WorkflowPath       string   `json:"workflow_path"`
	RequiredValidators []string `json:"required_validators"`
	Repository         string   `json:"repository"`
	FindingID          string   `json:"finding_id"`
	ParentExecutionID  string   `json:"parent_execution_id"`
	Attempt            int      `json:"attempt"`
	Workspace          string   `json:"workspace"`
	OutputDirectory    string   `json:"output_directory"`
	BaseSHA            string   `json:"base_sha"`
}

func (s *Service) delegateRemediation(ctx dbos.Context, input findingInput, classification harness.Classification, guidance string, required []string) (findingResult, error) {
	if !s.currentConfig().WritesEnabled {
		return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: "remediation-disabled"}, nil
	}

	if len(s.remediators) == 0 || s.validators == nil || s.artifacts == nil || s.stager == nil {
		return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: "remediation-unavailable"}, nil
	}

	preflight, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
		preflightErr := s.validators.Preflight(stepContext, required)
		if preflightErr != nil {
			return preflightErr.Error(), nil
		}

		return "", nil
	}, dbos.WithStepName("check-remediation-validation-tools"))
	if err != nil {
		return findingResult{}, err
	}

	if preflight != "" {
		workflowID, err := dbos.GetWorkflowID(ctx)
		if err != nil {
			return findingResult{}, err
		}

		classification.Summary = "Repair validation is unavailable: " + preflight + ". Required checks: " + strings.Join(required, ", ") + ". Configure the runner before requesting a repair. " + classification.Summary
		_, err = dbos.RunAsStep(ctx, func(stepContext context.Context) (harness.ActionItem, error) {
			return s.createBlockedNotification(stepContext, workflowID, input, classification)
		}, dbos.WithStepName("queue-validation-unavailable"))

		return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: "validation-unavailable"}, err
	}

	admission, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (remediationAdmission, error) {
		proposal, found, err := s.store.ActiveProposalForFinding(stepContext, input.Finding.ID)
		if err != nil || !found {
			return remediationAdmission{}, err
		}

		return remediationAdmission{ProposalID: proposal.ID, Status: proposal.Status}, nil
	}, dbos.WithStepName("check-active-remediation-proposal"))
	if err != nil {
		return findingResult{}, err
	}

	if admission.ProposalID != "" {
		outcome := "remediation-awaiting-approval"
		if admission.Status == harness.ProposalApproved {
			outcome = "remediation-submission-in-progress"
		}

		return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: outcome}, nil
	}

	attributes, err := execution.Attributes(input.Finding.Repository, "remediation", input.Finding.ID)
	if err != nil {
		return findingResult{}, err
	}

	_, err = dbos.RunWorkflow(ctx, s.remediationWorkflow, remediationInput{Finding: input.Finding, Classification: classification, Guidance: guidance, Attempt: 1, RequiredValidators: required, WorkflowPath: input.WorkflowPath},
		dbos.WithWorkflowID(remediationExecutionID(input.Finding.ID, classification.ID)), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		return findingResult{}, err
	}

	return findingResult{FindingID: input.Finding.ID, Disposition: string(classification.Disposition), Outcome: "remediation-started"}, nil
}

func remediationExecutionID(findingID, classificationID string) string {
	return "remediate:" + safe(findingID) + ":" + safe(classificationID)
}

func (s *Service) remediationWorkflow(ctx dbos.Context, input remediationInput) (remediationResult, error) {
	if input.Finding.Repository == "" || input.Classification.Disposition != harness.NonTransient {
		return remediationResult{}, errInvalidRemediationInput
	}

	parentExecutionID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return remediationResult{}, err
	}

	base, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (remediationBase, error) {
		branch, sha, err := s.stager.CurrentBase(stepContext, input.Finding.Repository)

		return remediationBase{Branch: branch, SHA: sha}, err
	}, dbos.WithStepName("resolve-remediation-base"), dbos.WithStepMaxRetries(3))
	if err != nil {
		return remediationResult{}, err
	}

	validationFailed := false

	for attempt := input.Attempt; attempt <= 3; attempt++ {
		current := input
		current.Attempt = attempt

		agentResult, err := s.runAgentChild(ctx, agentAttemptInput{
			remediationInput:  current,
			ParentExecutionID: parentExecutionID, BaseSHA: base.SHA,
		})
		if err != nil {
			return remediationResult{}, err
		}

		if agentResult.PatchPath == "" {
			persistNoChangeErr := s.persistNoChange(ctx, current, agentResult)
			if persistNoChangeErr != nil {
				return remediationResult{}, persistNoChangeErr
			}

			if validationFailed {
				return remediationResult{Outcome: "validation-failed"}, nil
			}

			return remediationResult{Outcome: "no-change-required"}, nil
		}

		patch, log, err := s.persistAgentArtifacts(ctx, current, agentResult)
		if err != nil {
			return remediationResult{}, err
		}

		validationResults, err := s.runValidationChild(ctx, validationInput{
			WorkflowPath:       input.WorkflowPath,
			RequiredValidators: input.RequiredValidators,
			Repository:         input.Finding.Repository, FindingID: input.Finding.ID,
			ParentExecutionID: parentExecutionID, Attempt: attempt, Workspace: agentResult.Workspace,
			OutputDirectory: agentResult.OutputDirectory, BaseSHA: base.SHA,
		})
		if err != nil {
			return remediationResult{}, err
		}

		validationRecord, err := s.persistValidation(ctx, current, agentResult.OutputDirectory, validationResults)
		if err != nil {
			return remediationResult{}, err
		}

		if !validationPassed(validationResults) {
			validationFailed = true

			if attempt == 3 {
				return remediationResult{Outcome: "validation-failed"}, nil
			}

			input.Guidance, err = s.validationFeedback(ctx, current, patch, validationResults, agentResult.OutputDirectory)
			if err != nil {
				return remediationResult{}, err
			}

			continue
		}

		stage, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (remediation.StageResult, error) {
			if !s.currentConfig().WritesEnabled {
				return remediation.StageResult{}, errWritesDisabled
			}

			result, err := s.stageValidatedPatch(stepContext, remediation.StageInput{
				Repository: input.Finding.Repository,
				FindingID:  input.Finding.ID + fmt.Sprintf("-%d", attempt), Summary: remediationCommitMessage(input, agentResult), BaseSHA: base.SHA,
				Commits: agentResult.Commits,
			}, patch)
			if err != nil {
				return remediation.StageResult{}, err
			}

			_, err = s.store.AppendActionEvent(stepContext, state.ActionEvent{
				EventKey: "pushed-branch:" + parentExecutionID + fmt.Sprintf(":%d", attempt), Action: "pushed-branch",
				ActorType: state.ActionActorSnapforge, ActorIdentity: "Snapforge", ExecutionID: parentExecutionID,
				Repository: input.Finding.Repository, Branch: result.Branch, CommitSHA: result.CommitSHA,
				ExternalURL: "https://github.com/" + result.Repository + "/commit/" + result.CommitSHA, ExternalLabel: "View commit",
			})

			return result, err
		}, dbos.WithStepName(fmt.Sprintf("stage-remediation-%d", attempt)), dbos.WithStepMaxRetries(2))
		if err != nil {
			return remediationResult{}, err
		}

		proposal, item, err := s.createProposal(ctx, current, base.SHA, patch, log, validationRecord, stage, agentResult.Summary)
		if err != nil {
			return remediationResult{}, err
		}

		decision, err := dbos.Recv[harness.Decision](ctx, "decision", 365*24*time.Hour)
		if err != nil {
			return remediationResult{}, err
		}

		if decision.ActionID != item.ID {
			return remediationResult{}, errProposalDecisionMismatch
		}

		if decision.State == harness.ActionRevision {
			input.Guidance = decision.Guidance
			proposal.Status, proposal.UpdatedAt = harness.ProposalRejected, time.Now().UTC()

			saveProposalErr := s.saveProposal(ctx, proposal, "record-revision-request")
			if saveProposalErr != nil {
				return remediationResult{}, saveProposalErr
			}

			expireProposalArtifactsErr := s.expireProposalArtifacts(ctx, input.Classification.ID, "expire-revision-artifacts")
			if expireProposalArtifactsErr != nil {
				return remediationResult{}, expireProposalArtifactsErr
			}

			continue
		}

		if decision.State != harness.ActionApproved {
			proposal.Status, proposal.UpdatedAt = harness.ProposalRejected, time.Now().UTC()

			saveProposalErr2 := s.saveProposal(ctx, proposal, "record-remediation-rejection")
			if saveProposalErr2 != nil {
				return remediationResult{}, saveProposalErr2
			}

			return remediationResult{ProposalID: proposal.ID, Outcome: "rejected"}, s.expireProposalArtifacts(ctx, input.Classification.ID, "expire-rejected-artifacts")
		}

		proposal.Status, proposal.UpdatedAt = harness.ProposalApproved, time.Now().UTC()

		saveProposalErr3 := s.saveProposal(ctx, proposal, "record-remediation-approval")
		if saveProposalErr3 != nil {
			return remediationResult{}, saveProposalErr3
		}

		url, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
			if !s.currentConfig().WritesEnabled {
				return "", errWritesDisabled
			}

			url, err := s.stager.Submit(stepContext, remediation.SubmitInput{
				Repository:        proposal.Repository,
				StagingRepository: proposal.StagingRepository, Branch: proposal.StagingBranch, StagingCommitSHA: proposal.StagingCommitSHA, BaseSHA: proposal.BaseSHA,
				Title: remediationCommitMessage(input, agentResult), Body: proposalBody(input, proposal, agentResult.Summary, s.currentConfig().NotificationUser),
			})
			if err != nil {
				return "", err
			}

			_, err = s.store.AppendActionEvent(stepContext, state.ActionEvent{
				EventKey: "opened-pull-request:" + proposal.ID, Action: "opened-pull-request",
				ActorType: state.ActionActorSnapforge, ActorIdentity: "Snapforge", ExecutionID: parentExecutionID,
				Repository: proposal.Repository, Branch: proposal.StagingBranch, CommitSHA: proposal.StagingCommitSHA,
				ExternalURL: url, ExternalLabel: "View pull request",
			})

			return url, err
		}, dbos.WithStepName("submit-approved-pull-request"), dbos.WithStepMaxRetries(2))
		if err != nil {
			return remediationResult{}, err
		}

		proposal.Status, proposal.PullRequestURL, proposal.UpdatedAt = harness.ProposalSubmitted, url, time.Now().UTC()

		return remediationResult{ProposalID: proposal.ID, PullRequestURL: url, Outcome: "pull-request-submitted"}, s.saveProposal(ctx, proposal, "record-submitted-pull-request")
	}

	return remediationResult{Outcome: "revision-limit-reached"}, nil
}

func (s *Service) persistNoChange(ctx dbos.Context, input remediationInput, result remediation.Result) error {
	_, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (artifact.Record, error) {
		log, err := s.putFile(stepContext, input, artifactFile{Kind: "agent-log", Root: result.OutputDirectory, Path: result.LogPath, Limit: 100 << 20, ExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour)})
		if err != nil {
			return artifact.Record{}, err
		}

		_, auditErr := s.store.AppendAudit(stepContext, map[string]any{
			"repo": input.Finding.Repository, "action": "remediation", "status": "no-change-required",
			"finding_id": input.Finding.ID, "agent_log": log.Reference,
		})

		return log, auditErr
	}, dbos.WithStepName(fmt.Sprintf("persist-no-change-remediation-%d", input.Attempt)))

	return err
}

func (s *Service) runAgentChild(ctx dbos.Context, input agentAttemptInput) (remediation.Result, error) {
	attributes, err := execution.Attributes(input.Finding.Repository, "agent-remediation", input.Finding.ID)
	if err != nil {
		return remediation.Result{}, err
	}

	handle, err := dbos.RunWorkflow(ctx, s.agentWorkflow, input, dbos.WithWorkflowID(agentExecutionID(input.ParentExecutionID, input.Attempt)),
		dbos.WithWorkflowAttributes(attributes), dbos.WithQueue(s.agentQ))
	if err != nil {
		return remediation.Result{}, err
	}

	return handle.GetResult()
}

func (s *Service) agentWorkflow(ctx dbos.Context, input agentAttemptInput) (remediation.Result, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (remediation.Result, error) {
		if !s.currentConfig().WritesEnabled {
			return remediation.Result{}, errWritesDisabled
		}

		preflightErr := s.validators.Preflight(stepContext, input.RequiredValidators)
		if preflightErr != nil {
			return remediation.Result{}, preflightErr
		}

		candidate := remediation.Input{
			ExecutionID: fmt.Sprintf("%s-%d", input.Classification.ID, input.Attempt), Finding: input.Finding,
			Classification: input.Classification, BaseSHA: input.BaseSHA, ContextRef: input.Finding.ObservationRef, Guidance: input.Guidance,
		}

		owner, err := remediation.Select(s.remediators, candidate)
		if err != nil {
			return remediation.Result{}, err
		}
		// Tool preflight may block while the operator disables writes.
		if !s.currentConfig().WritesEnabled {
			return remediation.Result{}, errWritesDisabled
		}

		return owner.Remediate(stepContext, candidate)
	}, dbos.WithStepName("invoke-remediation-agent"), dbos.WithStepMaxRetries(1))
}

func (s *Service) runValidationChild(ctx dbos.Context, input validationInput) ([]validation.Result, error) {
	attributes, err := execution.Attributes(input.Repository, "snap-validation", input.FindingID)
	if err != nil {
		return nil, err
	}

	handle, err := dbos.RunWorkflow(ctx, s.validationWorkflow, input,
		dbos.WithWorkflowID(validationExecutionID(input.ParentExecutionID, input.Attempt)),
		dbos.WithWorkflowAttributes(attributes), dbos.WithQueue(s.validationQ))
	if err != nil {
		return nil, err
	}

	return handle.GetResult()
}

func agentExecutionID(parentExecutionID string, attempt int) string {
	return fmt.Sprintf("agent:%s:%d", safe(parentExecutionID), attempt)
}

func validationExecutionID(parentExecutionID string, attempt int) string {
	return fmt.Sprintf("validate:%s:%d", safe(parentExecutionID), attempt)
}

func (s *Service) persistAgentArtifacts(ctx dbos.Context, input remediationInput, result remediation.Result) (artifact.Record, artifact.Record, error) {
	records, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (agentArtifactRecords, error) {
		patch, err := s.putFile(stepContext, input, artifactFile{Kind: "patch", Root: result.OutputDirectory, Path: result.PatchPath, Limit: 50 << 20})
		if err != nil {
			return agentArtifactRecords{}, err
		}

		log, err := s.putFile(stepContext, input, artifactFile{Kind: "agent-log", Root: result.OutputDirectory, Path: result.LogPath, Limit: 100 << 20, ExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour)})

		return agentArtifactRecords{Patch: patch, Log: log}, err
	}, dbos.WithStepName(fmt.Sprintf("persist-agent-artifacts-%d", input.Attempt)))

	return records.Patch, records.Log, err
}
