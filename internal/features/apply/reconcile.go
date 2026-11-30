package apply

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/notification"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errUnobservedEffect = errors.New("effect still awaits reconciliation")

type pullRequestFinder interface {
	FindApprovedPullRequest(context.Context, remediation.SubmitInput) (string, error)
}

func reconcileEffect(ctx context.Context, dependencies Dependencies, request Request, action snapshot.PendingAction, reservedAt time.Time) (operation.Envelope, error) {
	if dependencies.GitHub == nil {
		return operation.Envelope{}, fmt.Errorf("%w: target credential unavailable", errUnobservedEffect)
	}

	var (
		receipt *operation.EffectReceipt
		err     error
	)

	switch request.Action {
	case operation.ActionApprove:
		receipt, err = reconcilePullRequest(ctx, dependencies.PullRequests, action)
	case operation.ActionCancel, operation.ActionRerun:
		receipt, err = reconcileRun(ctx, dependencies.GitHub, request.Action, action)
	case operation.ActionNotify:
		receipt, err = reconcileComment(ctx, dependencies.GitHub, action, reservedAt)
	}

	if err != nil {
		return operation.Envelope{}, fmt.Errorf("%w: %w", errUnobservedEffect, err)
	}

	if receipt == nil {
		return operation.Envelope{}, errUnobservedEffect
	}

	return withReceipt(request, operation.OutcomeAlreadyApplied, "GitHub confirms the reserved target effect", *receipt), nil
}

func reconcilePullRequest(ctx context.Context, submitter PullRequestSubmitter, action snapshot.PendingAction) (*operation.EffectReceipt, error) {
	finder, ok := submitter.(pullRequestFinder)
	if !ok || action.Review == nil {
		return nil, nil
	}

	review := action.Review

	url, err := finder.FindApprovedPullRequest(ctx, remediation.SubmitInput{
		Repository: action.Repository, StagingRepository: review.StagingRepository, Branch: review.StagingBranch,
		StagingCommitSHA: review.StagingCommitSHA, BaseSHA: review.BaseSHA,
	})
	if err != nil || url == "" {
		return nil, err
	}

	if !validPullRequestURL(action.Repository, url) {
		return nil, errInvalidPRURL
	}

	number, err := strconv.Atoi(url[strings.LastIndex(url, "/")+1:])
	if err != nil {
		return nil, err
	}

	return &operation.EffectReceipt{Effect: operation.EffectPullRequest, Repository: action.Repository, URL: url, Number: number}, nil
}

func reconcileRun(ctx context.Context, github GitHub, verb operation.Action, action snapshot.PendingAction) (*operation.EffectReceipt, error) {
	if action.Effect == nil || action.Effect.Run == nil {
		return nil, nil
	}

	run := *action.Effect.Run
	path := fmt.Sprintf("repos/%s/actions/runs/%d", run.Repository, run.ID)

	var current struct {
		Attempt    int    `json:"run_attempt"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	}
	if err := github.Get(ctx, path, &current); err != nil {
		return nil, err
	}

	if current.HeadSHA == "" || current.HeadSHA != action.Effect.HeadSHA {
		return nil, nil
	}

	switch {
	case verb == operation.ActionRerun && run.Attempt == 1 && current.Attempt > run.Attempt:
		receipt := runReceipt(operation.EffectRerun, run)

		return &receipt, nil
	case verb == operation.ActionCancel && current.Attempt == run.Attempt && current.Status == "completed" && current.Conclusion == "cancelled":
		receipt := runReceipt(operation.EffectCancel, run)

		return &receipt, nil
	default:
		return nil, nil
	}
}

func reconcileComment(ctx context.Context, github GitHub, action snapshot.PendingAction, reservedAt time.Time) (*operation.EffectReceipt, error) {
	if action.Effect == nil || action.Effect.IssueNumber <= 0 || reservedAt.IsZero() {
		return nil, nil
	}

	notifier, err := notification.New(github, "clwsgruk")
	if err != nil {
		return nil, err
	}

	observed, err := notifier.ObservedFYI(ctx, notification.Candidate{
		Repository: action.Repository, Number: action.Effect.IssueNumber, Kind: action.Effect.IssueKind,
	}, reservedAt)
	if err != nil || !observed {
		return nil, err
	}

	receipt := commentReceipt(action)

	return &receipt, nil
}
