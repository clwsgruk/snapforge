package ledger

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// WorkItem identifies one reserved operation in an Actions matrix.
type WorkItem struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Route      string `json:"route"`
}

// Matrix is the bounded set of jobs the publisher admitted.
type Matrix struct {
	Include []WorkItem `json:"include"`
}

// ResultReceipt is the durable result of publishing one trusted handoff.
// CommitSHA is resolved from the immutable record's creation commit.
type ResultReceipt struct {
	SchemaVersion   string            `json:"schema_version"`
	Handoff         ResultHandoff     `json:"handoff"`
	EventID         string            `json:"event_id"`
	Outcome         operation.Outcome `json:"outcome"`
	Accepted        bool              `json:"accepted"`
	ChildID         string            `json:"child_id,omitempty"`
	Classifications Matrix            `json:"classifications"`
	CommitSHA       string            `json:"commit_sha,omitempty"`
}

func (h ResultHandoff) receiptPath() string {
	return fmt.Sprintf("publication/results/%d/%d/%s/%s.json", h.RunID, h.RunAttempt, h.Phase, h.OperationID)
}

func (a *GitAPI) findResultReceipt(ctx context.Context, head Head, handoff ResultHandoff) (ResultReceipt, bool, error) {
	path := handoff.receiptPath()

	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return ResultReceipt{}, false, nil
	}

	if err != nil {
		return ResultReceipt{}, false, err
	}

	var receipt ResultReceipt
	if err := decodeRecord(data, &receipt); err != nil {
		return ResultReceipt{}, false, fmt.Errorf("decode direct receipt: %w", err)
	}

	if receipt.SchemaVersion != RecordSchemaVersion || receipt.CommitSHA != "" || receipt.Handoff != handoff || !operation.ValidIdentifier(receipt.EventID) {
		return ResultReceipt{}, false, fmt.Errorf("%w: different result bound to %s", ErrEventConflict, path)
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
