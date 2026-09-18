package maintenance

import (
	"context"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// submitApprovedProposal records approval before attempting publication, then
// records the submitted proposal after the same durable mutation succeeds.
func (s *Service) submitApprovedProposal(ctx dbos.Context, input remediationInput, proposal harness.Proposal, agentResult remediation.Result, executionID string) (remediationResult, error) {
	proposal.Status, proposal.UpdatedAt = harness.ProposalApproved, time.Now().UTC()

	approvalErr := s.saveProposal(ctx, proposal, "record-remediation-approval")
	if approvalErr != nil {
		return remediationResult{}, approvalErr
	}

	url, err := dbos.RunAsStep(ctx, func(stepContext context.Context) (string, error) {
		if !s.currentConfig().WritesEnabled {
			return "", errWritesDisabled
		}

		url, err := s.stager.Submit(stepContext, remediation.SubmitInput{
			Repository:        proposal.Repository,
			StagingRepository: proposal.StagingRepository,
			Branch:            proposal.StagingBranch,
			StagingCommitSHA:  proposal.StagingCommitSHA,
			BaseSHA:           proposal.BaseSHA,
			Title:             remediationCommitMessage(input, agentResult),
			Body:              proposalBody(input, proposal, agentResult.Summary, s.currentConfig().NotificationUser),
		})
		if err != nil {
			return "", err
		}

		_, err = s.store.AppendActionEvent(stepContext, state.ActionEvent{
			EventKey:      "opened-pull-request:" + proposal.ID,
			Action:        "opened-pull-request",
			ActorType:     state.ActionActorSnapforge,
			ActorIdentity: "Snapforge",
			ExecutionID:   executionID,
			Repository:    proposal.Repository,
			Branch:        proposal.StagingBranch,
			CommitSHA:     proposal.StagingCommitSHA,
			ExternalURL:   url,
			ExternalLabel: "View pull request",
		})

		return url, err
	}, dbos.WithStepName("submit-approved-pull-request"), dbos.WithStepMaxRetries(2))
	if err != nil {
		return remediationResult{}, err
	}

	proposal.Status, proposal.PullRequestURL, proposal.UpdatedAt = harness.ProposalSubmitted, url, time.Now().UTC()

	return remediationResult{ProposalID: proposal.ID, PullRequestURL: url, Outcome: "pull-request-submitted"}, s.saveProposal(ctx, proposal, "record-submitted-pull-request")
}
