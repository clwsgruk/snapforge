package maintenance

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/artifact"
	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/remediation"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/validation"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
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

type proposalBundle struct {
	Proposal harness.Proposal
	Item     harness.ActionItem
}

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
		if err := s.validators.Preflight(stepContext, required); err != nil {
			return err.Error(), nil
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
		return remediationResult{}, errors.New("remediation requires one repository and a non-transient classification")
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
			if err := s.persistNoChange(ctx, current, agentResult); err != nil {
				return remediationResult{}, err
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
		stage, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (remediation.StageResult, error) {
			if !s.currentConfig().WritesEnabled {
				return remediation.StageResult{}, errors.New("GitHub writes are disabled")
			}
			result, err := s.stageValidatedPatch(stepContext, remediation.StageInput{
				Repository: input.Finding.Repository,
				FindingID:  input.Finding.ID + fmt.Sprintf("-%d", attempt), Summary: "maintenance: " + input.Finding.Summary, BaseSHA: base.SHA,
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
			return remediationResult{}, errors.New("received a decision for a different remediation proposal")
		}
		if decision.State == harness.ActionRevision {
			input.Guidance = decision.Guidance
			proposal.Status, proposal.UpdatedAt = harness.ProposalRejected, time.Now().UTC()
			if err := s.saveProposal(ctx, proposal, "record-revision-request"); err != nil {
				return remediationResult{}, err
			}
			if err := s.expireProposalArtifacts(ctx, input.Classification.ID, "expire-revision-artifacts"); err != nil {
				return remediationResult{}, err
			}
			continue
		}
		if decision.State != harness.ActionApproved {
			proposal.Status, proposal.UpdatedAt = harness.ProposalRejected, time.Now().UTC()
			if err := s.saveProposal(ctx, proposal, "record-remediation-rejection"); err != nil {
				return remediationResult{}, err
			}
			return remediationResult{ProposalID: proposal.ID, Outcome: "rejected"}, s.expireProposalArtifacts(ctx, input.Classification.ID, "expire-rejected-artifacts")
		}
		proposal.Status, proposal.UpdatedAt = harness.ProposalApproved, time.Now().UTC()
		if err := s.saveProposal(ctx, proposal, "record-remediation-approval"); err != nil {
			return remediationResult{}, err
		}
		url, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
			if !s.currentConfig().WritesEnabled {
				return "", errors.New("GitHub writes are disabled")
			}
			url, err := s.stager.Submit(stepContext, remediation.SubmitInput{
				Repository:        proposal.Repository,
				StagingRepository: proposal.StagingRepository, Branch: proposal.StagingBranch, StagingCommitSHA: proposal.StagingCommitSHA, BaseSHA: proposal.BaseSHA,
				Title: "maintenance: " + input.Finding.Summary, Body: proposalBody(input, proposal),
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
			return remediation.Result{}, errors.New("GitHub writes are disabled")
		}
		if err := s.validators.Preflight(stepContext, input.RequiredValidators); err != nil {
			return remediation.Result{}, err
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
			return remediation.Result{}, errors.New("GitHub writes are disabled")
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

func (s *Service) validationWorkflow(ctx dbos.Context, input validationInput) ([]validation.Result, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) ([]validation.Result, error) {
		config := s.currentConfig()
		validationContext, cancel := context.WithTimeout(stepContext, config.ValidationTimeout)
		defer cancel()
		output, err := prepareValidationOutput(input.OutputDirectory)
		if err != nil {
			return nil, err
		}
		return s.validators.Validate(validationContext, validation.Input{
			WorkflowPath:       input.WorkflowPath,
			RequiredValidators: input.RequiredValidators,
			ExecutionID:        fmt.Sprintf("validate-%s-%d", input.FindingID, input.Attempt),
			Repository:         input.Repository, Workspace: input.Workspace, BaseSHA: input.BaseSHA, OutputDir: output, Architecture: config.ValidationArch,
		})
	}, dbos.WithStepName("build-and-test-snap"))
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

func (s *Service) persistValidation(ctx dbos.Context, input remediationInput, directory string, results []validation.Result) (artifact.Record, error) {
	return dbos.RunAsStep(ctx, func(stepContext context.Context) (artifact.Record, error) {
		stored := append([]validation.Result(nil), results...)
		for resultIndex := range stored {
			stored[resultIndex].Commands = append([]validation.CommandResult(nil), results[resultIndex].Commands...)
			for commandIndex := range stored[resultIndex].Commands {
				path := stored[resultIndex].Commands[commandIndex].LogPath
				record, err := s.putFile(stepContext, input, artifactFile{Kind: "validation-log", Root: directory, Path: path, Limit: 100 << 20})
				if err != nil {
					return artifact.Record{}, err
				}
				stored[resultIndex].Commands[commandIndex].LogPath = record.Reference
			}
			stored[resultIndex].SnapPaths = append([]string(nil), results[resultIndex].SnapPaths...)
			for snapIndex, path := range stored[resultIndex].SnapPaths {
				record, err := s.putFile(stepContext, input, artifactFile{Kind: "snap-build", Root: directory, Path: path, Limit: 5 << 30})
				if err != nil {
					return artifact.Record{}, err
				}
				stored[resultIndex].SnapPaths[snapIndex] = record.Reference
			}
		}
		payload, err := json.Marshal(stored)
		if err != nil {
			return artifact.Record{}, err
		}
		return s.artifacts.Put(stepContext, artifact.Record{
			ExecutionID: input.Classification.ID, Repository: input.Finding.Repository,
			Kind: "validation", Pinned: true,
		}, bytes.NewReader(payload), 1<<20)
	}, dbos.WithStepName(fmt.Sprintf("persist-validation-%d", input.Attempt)))
}

func (s *Service) createProposal(ctx dbos.Context, input remediationInput, baseSHA string, patch, log, validationRecord artifact.Record,
	stage remediation.StageResult, summary string,
) (harness.Proposal, harness.ActionItem, error) {
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return harness.Proposal{}, harness.ActionItem{}, err
	}
	bundle, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (proposalBundle, error) {
		identity := sha256.Sum256([]byte(input.Finding.ID + fmt.Sprint(input.Attempt) + patch.SHA256 + validationRecord.SHA256 + stage.CommitSHA))
		proposal := harness.Proposal{
			ID: "proposal-" + hex.EncodeToString(identity[:12]), FindingID: input.Finding.ID, ExecutionID: workflowID,
			Repository: input.Finding.Repository, BaseSHA: baseSHA, PatchRef: patch.Reference, PatchHash: patch.SHA256,
			ValidationRef: validationRecord.Reference, ValidationHash: validationRecord.SHA256, StagingRepository: stage.Repository,
			StagingBranch: stage.Branch, StagingCommitSHA: stage.CommitSHA, Status: harness.ProposalAwaitingApproval,
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		bindingBytes, _ := json.Marshal([]string{proposal.BaseSHA, proposal.PatchHash, proposal.ValidationHash, proposal.StagingCommitSHA}) // A string slice has no unsupported JSON values.
		binding := sha256.Sum256(bindingBytes)
		nonce := make([]byte, 24)
		if _, err := rand.Read(nonce); err != nil {
			return proposalBundle{}, err
		}
		item := harness.ActionItem{
			ID: "approve:" + proposal.ID, Kind: "remediation-approval", Repository: proposal.Repository,
			FindingID: proposal.FindingID, ExecutionID: workflowID, ProposalID: proposal.ID, Title: "Approve pull request: " + input.Finding.Summary,
			Summary: fmt.Sprintf("%s Validation passed; staged commit %s. Agent log: %s", summary, stage.CommitSHA, log.Reference),
			State:   harness.ActionPending, BindingHash: hex.EncodeToString(binding[:]), Nonce: hex.EncodeToString(nonce),
			CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
		}
		if err := s.store.SaveProposal(stepContext, proposal); err != nil {
			return proposalBundle{}, err
		}
		if err := s.store.CreateActionItem(stepContext, item); err != nil {
			return proposalBundle{}, err
		}
		return proposalBundle{Proposal: proposal, Item: item}, nil
	}, dbos.WithStepName(fmt.Sprintf("queue-remediation-approval-%d", input.Attempt)))
	return bundle.Proposal, bundle.Item, err
}

func (s *Service) saveProposal(ctx dbos.Context, proposal harness.Proposal, stepName string) error {
	_, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		return true, s.store.SaveProposal(stepContext, proposal)
	}, dbos.WithStepName(stepName))
	return err
}

func (s *Service) expireProposalArtifacts(ctx dbos.Context, executionID, stepName string) error {
	_, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (bool, error) {
		return true, s.artifacts.RetainExecution(stepContext, executionID, false, time.Now().UTC().Add(90*24*time.Hour))
	}, dbos.WithStepName(stepName))
	return err
}

func proposalBody(input remediationInput, proposal harness.Proposal) string {
	return fmt.Sprintf("Automated remediation for `%s`.\n\nClassification: %s\n\nPatch: `%s`\nValidation: `%s`\nStaging commit: `%s`",
		input.Finding.ID, input.Classification.Summary, proposal.PatchHash, proposal.ValidationHash, proposal.StagingCommitSHA)
}
