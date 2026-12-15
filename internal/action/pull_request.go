package action

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// ErrApprovalNoLongerCurrent means the exact repair is no longer authorized.
	ErrApprovalNoLongerCurrent = errors.New("proposal approval is no longer current")
	// ErrApprovalExpired means the approval or its validation evidence expired.
	ErrApprovalExpired = errors.New("proposal or its validation evidence expired")

	errMissingPRSubmitter = errors.New("pull request submitter is not configured")
	errInvalidPRURL       = errors.New("pull request submitter returned an invalid target URL")
)

func openPullRequest(ctx context.Context, submitter PullRequestSubmitter, request Request, action databranch.PendingAction, dashboard databranch.Dashboard) (operation.Envelope, error) {
	review := action.Review
	if review == nil || review.BaseSHA == "" || review.StagingRepository == "" || review.StagingBranch == "" || review.StagingCommitSHA == "" {
		return result(request, operation.OutcomeStaleBinding, "stale binding: exact staged proposal is unavailable", false), nil
	}

	if submitter == nil {
		return operation.Envelope{}, errMissingPRSubmitter
	}

	title := strings.TrimSpace(action.Summary)
	if title == "" || !operation.IsDiagnostic(title) || strings.ContainsAny(title, "\r\n") {
		return result(request, operation.OutcomePolicyRefused, "policy refused: proposal has no single-line pull request title", false), nil
	}

	body := pullRequestBody(action, dashboard)

	prURL, err := submitter.Submit(ctx, SubmitInput{
		Repository: action.Repository, StagingRepository: review.StagingRepository, Branch: review.StagingBranch,
		StagingCommitSHA: review.StagingCommitSHA, BaseSHA: review.BaseSHA, Title: title, Body: body,
	})
	if errors.Is(err, ErrApprovalExpired) {
		return result(request, operation.OutcomeExpired, "Proposal or validation evidence expired before the write", false), nil
	}

	if errors.Is(err, ErrApprovalNoLongerCurrent) {
		return result(request, operation.OutcomeStaleBinding, "The finding or approval changed before the write", false), nil
	}

	if err != nil {
		return operation.Envelope{}, fmt.Errorf("open or reuse approved pull request: %w", err)
	}

	receipt, err := pullRequestReceipt(action.Repository, prURL)
	if err != nil {
		return operation.Envelope{}, err
	}

	return withReceipt(request, operation.OutcomeCompleted, "pull request opened or reused: "+prURL, *receipt), nil
}

// Only accept the exact URL that the publisher can bind to a positive PR number.
func pullRequestReceipt(repository, url string) (*operation.EffectReceipt, error) {
	raw, ok := strings.CutPrefix(url, "https://github.com/"+repository+"/pull/")

	number, err := strconv.Atoi(raw)
	if !ok || !operation.ValidRepository(repository) || err != nil || number <= 0 || strconv.Itoa(number) != raw {
		return nil, errInvalidPRURL
	}

	return &operation.EffectReceipt{Effect: operation.EffectPullRequest, Repository: repository, URL: url, Number: number}, nil
}
