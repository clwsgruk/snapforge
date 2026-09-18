package maintenance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"

	"github.com/clwsgruk/snapforge/internal/features/remediation"

	"github.com/clwsgruk/snapforge/internal/harness"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

type proposalBundle struct {
	Proposal harness.Proposal
	Item     harness.ActionItem
}

func (s *Service) createProposal(ctx dbos.Context, input remediationInput, baseSHA string, patch, log, validationRecord artifact.Record,
	stage remediation.StageResult, summary string,
) (harness.Proposal, harness.ActionItem, error) {
	workflowID, err := dbos.GetWorkflowID(ctx)
	if err != nil {
		return harness.Proposal{}, harness.ActionItem{}, err
	}

	bundle, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (proposalBundle, error) {
		identity := sha256.Sum256([]byte(input.Finding.ID + strconv.Itoa(input.Attempt) + patch.SHA256 + validationRecord.SHA256 + stage.CommitSHA))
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

		_, readErr := rand.Read(nonce)
		if readErr != nil {
			return proposalBundle{}, readErr
		}

		item := harness.ActionItem{
			ID: "approve:" + proposal.ID, Kind: "remediation-approval", Repository: proposal.Repository,
			FindingID: proposal.FindingID, ExecutionID: workflowID, ProposalID: proposal.ID, Title: "Approve pull request: " + input.Finding.Summary,
			Summary: fmt.Sprintf("%s Validation passed; staged commit %s. Agent log: %s", summary, stage.CommitSHA, log.Reference),
			State:   harness.ActionPending, BindingHash: hex.EncodeToString(binding[:]), Nonce: hex.EncodeToString(nonce),
			CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(30 * 24 * time.Hour),
		}

		saveProposalErr := s.store.SaveProposal(stepContext, proposal)
		if saveProposalErr != nil {
			return proposalBundle{}, saveProposalErr
		}

		createActionItemErr := s.store.CreateActionItem(stepContext, item)
		if createActionItemErr != nil {
			return proposalBundle{}, createActionItemErr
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
