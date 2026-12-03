package ledger

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

func (a *GitAPI) findResultReceipt(ctx context.Context, head Head, handoff databranch.ResultHandoff) (databranch.ResultReceipt, bool, error) {
	path := handoff.ReceiptPath()

	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return databranch.ResultReceipt{}, false, nil
	}

	if err != nil {
		return databranch.ResultReceipt{}, false, err
	}

	receipt, err := databranch.DecodeResultReceipt(data, handoff)
	if err != nil {
		return databranch.ResultReceipt{}, false, fmt.Errorf("%w: %w", ErrEventConflict, err)
	}

	receipt.CommitSHA, err = a.recordCommit(ctx, head, path)

	return receipt, err == nil, err
}

func (a *GitAPI) recordCommit(ctx context.Context, head Head, path string) (string, error) {
	var commits []struct {
		SHA string `json:"sha"`
	}

	query := url.Values{"sha": {head.CommitSHA}, "path": {path}, "per_page": {"1"}}
	if err := a.do(ctx, http.MethodGet, a.repoPath("/commits?")+query.Encode(), nil, &commits); err != nil {
		return "", err
	}

	if len(commits) != 1 || !validCommitSHA(commits[0].SHA) {
		return "", fmt.Errorf("%w: missing commit for %s", ErrPublicationNotConfirmed, path)
	}

	return commits[0].SHA, nil
}
