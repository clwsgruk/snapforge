package dashboard

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

// ApprovalReview exposes the exact proposal behind a pending decision, without
// internal artifact references. Artifacts remain available in the execution view.
type ApprovalReview struct {
	Summary           string `json:"summary"`
	FailureURL        string `json:"failure_url,omitempty"`
	CompareURL        string `json:"compare_url"`
	BranchURL         string `json:"branch_url"`
	BaseCommitURL     string `json:"base_commit_url"`
	StagedCommitURL   string `json:"staged_commit_url"`
	BaseSHA           string `json:"base_sha"`
	StagingCommitSHA  string `json:"staging_commit_sha"`
	StagingRepository string `json:"staging_repository"`
	StagingBranch     string `json:"staging_branch"`
}

type approvalRepository interface {
	Proposal(context.Context, string) (harness.Proposal, error)
	Finding(context.Context, string) (harness.Finding, error)
}

var (
	reviewRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	reviewCommit     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func (s *Service) approvalReviews(ctx context.Context, actions []harness.ActionItem) (map[string]ApprovalReview, error) {
	reviews := make(map[string]ApprovalReview)
	repository, ok := s.repository.(approvalRepository)
	if !ok {
		return reviews, nil
	}
	for _, action := range actions {
		if action.Kind != "remediation-approval" || action.State != harness.ActionPending || action.ProposalID == "" {
			continue
		}
		proposal, err := repository.Proposal(ctx, action.ProposalID)
		if errors.Is(err, sql.ErrNoRows) {
			continue // Missing review evidence must not hide other dashboard work.
		}
		if err != nil {
			return nil, fmt.Errorf("load approval proposal %s: %w", action.ProposalID, err)
		}
		if proposal.ID != action.ProposalID || proposal.Repository != action.Repository || proposal.FindingID != action.FindingID || proposal.ExecutionID != action.ExecutionID || proposal.Status != harness.ProposalAwaitingApproval {
			continue
		}
		review, ok := proposalReview(action, proposal)
		if !ok {
			continue
		}
		finding, err := repository.Finding(ctx, action.FindingID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("load approval finding %s: %w", action.FindingID, err)
		}
		if err == nil && finding.Repository == action.Repository {
			review.FailureURL = finding.SourceURL
		}
		reviews[action.ID] = review
	}
	return reviews, nil
}

func proposalReview(action harness.ActionItem, proposal harness.Proposal) (ApprovalReview, bool) {
	if !reviewRepository.MatchString(proposal.Repository) || !reviewRepository.MatchString(proposal.StagingRepository) || !reviewCommit.MatchString(proposal.BaseSHA) || !reviewCommit.MatchString(proposal.StagingCommitSHA) || proposal.StagingBranch == "" {
		return ApprovalReview{}, false
	}
	bindingBytes, _ := json.Marshal([]string{proposal.BaseSHA, proposal.PatchHash, proposal.ValidationHash, proposal.StagingCommitSHA}) // A string slice always encodes.
	binding := sha256.Sum256(bindingBytes)
	if action.BindingHash != hex.EncodeToString(binding[:]) {
		return ApprovalReview{}, false
	}
	upstream := "https://github.com/" + proposal.Repository
	staging := "https://github.com/" + proposal.StagingRepository
	// The workflow's appended bookkeeping is presented as structured links instead.
	summary, _, _ := strings.Cut(action.Summary, " Validation passed; staged commit ")
	return ApprovalReview{
		Summary: summary,
		// Both commits belong to the same fork network. Pin the diff to the approved
		// SHAs, not a branch that can move after the operator starts reviewing.
		CompareURL:      upstream + "/compare/" + proposal.BaseSHA + "..." + proposal.StagingCommitSHA,
		BranchURL:       staging + "/tree/" + url.PathEscape(proposal.StagingBranch),
		BaseCommitURL:   upstream + "/commit/" + proposal.BaseSHA,
		StagedCommitURL: staging + "/commit/" + proposal.StagingCommitSHA,
		BaseSHA:         proposal.BaseSHA, StagingCommitSHA: proposal.StagingCommitSHA,
		StagingRepository: proposal.StagingRepository, StagingBranch: proposal.StagingBranch,
	}, true
}
