package apply

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var (
	// ErrApprovalNoLongerCurrent means the exact repair is no longer authorized.
	ErrApprovalNoLongerCurrent = errors.New("proposal approval is no longer current")
	// ErrApprovalExpired means the approval or its validation evidence expired.
	ErrApprovalExpired = errors.New("proposal or its validation evidence expired")

	errMissingPRSubmitter = errors.New("pull request submitter is not configured")
	errInvalidPRURL       = errors.New("pull request submitter returned an invalid target URL")
	prNumberPath          = regexp.MustCompile(`^/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[0-9]+$`)
)

func openPullRequest(ctx context.Context, submitter PullRequestSubmitter, request Request, action snapshot.PendingAction) (operation.Envelope, error) {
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

	body := fmt.Sprintf("Snapforge proposal %s for finding %s.", action.ProposalID, action.FindingID)

	prURL, err := submitter.Submit(ctx, remediation.SubmitInput{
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

	if !validPullRequestURL(action.Repository, prURL) {
		return operation.Envelope{}, fmt.Errorf("%w: %q", errInvalidPRURL, prURL)
	}

	number, err := strconv.Atoi(prURL[strings.LastIndex(prURL, "/")+1:])
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("parse validated pull request number: %w", err)
	}

	receipt := operation.EffectReceipt{Effect: operation.EffectPullRequest, Repository: action.Repository, URL: prURL, Number: number}

	return withReceipt(request, operation.OutcomeCompleted, "pull request opened or reused: "+prURL, receipt), nil
}

func validPullRequestURL(repository, value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery || !prNumberPath.MatchString(parsed.Path) {
		return false
	}

	return strings.HasPrefix(parsed.Path, "/"+repository+"/pull/") && parsed.String() == value
}
