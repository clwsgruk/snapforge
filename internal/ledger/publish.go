package ledger

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var errPublisherAPI = errors.New("ledger publisher requires a Git Data API client")

// Publication describes the confirmed branch update. CommitSHA is empty when
// every envelope was already acknowledged and no commit was necessary.
type Publication struct {
	Base         Head
	CommitSHA    string
	Acknowledged []string
	Attempts     int
}

// Publisher reduces and commits through the Git Data API without a checkout.
type Publisher struct {
	API        *GitAPI
	Reducer    Reducer
	Options    Options
	Attempts   int
	RetryDelay time.Duration
	// VerifyHead authenticates the exact base commit on direct writes and replay.
	VerifyHead func(context.Context, string) error
}

// Publish drains events into one atomic records+dashboard commit. A non-force
// ref update races safely with other publishers: the loser reloads and reduces
// the same envelopes again against the winner's head.
func (p *Publisher) Publish(ctx context.Context, events []operation.Envelope) (Publication, error) {
	return p.PublishWithCursor(ctx, events, nil)
}

// PublishWithCursor also persists an Actions collection high-water mark in the
// same commit, or in a cursor-only commit when no new envelopes were found.
func (p *Publisher) PublishWithCursor(ctx context.Context, events []operation.Envelope, cursor *PublicationCursor) (Publication, error) {
	return p.publishWithQuarantine(ctx, events, nil, cursor, nil, false)
}

func (p *Publisher) publishWithQuarantine(ctx context.Context, events []operation.Envelope, quarantined []QuarantineInput, cursor *PublicationCursor, backlog *databranch.PublicationBacklog, drain bool) (Publication, error) {
	if p.API == nil {
		return Publication{}, errPublisherAPI
	}

	attempts := p.maxAttempts()

	var lastErr error

	for attempt := 1; attempt <= attempts; attempt++ {
		head, err := p.API.currentHead(ctx)
		if err != nil {
			return Publication{}, err
		}

		reducer := p.Reducer
		if reducer == nil {
			reducer = BranchReducer{Loader: p.API, Options: p.Options}
		}

		change, err := reducer.Reduce(ctx, head, events)
		if err != nil {
			return Publication{}, err
		}

		change, err = ApplyQuarantine(change, quarantined, p.Options)
		if err != nil {
			return Publication{}, err
		}

		backlogChanged := drain && !publicationBacklogEqual(change.Dashboard.PublicationBacklog, backlog)
		if drain {
			change.Dashboard.PublicationBacklog = backlog
		}

		cursorChanged := cursor != nil && !cursor.Equal(change.Cursor)
		if cursorChanged {
			updated := *cursor
			change.Cursor = &updated
		}

		if change.Empty() && !cursorChanged && !backlogChanged {
			return Publication{Base: head, Acknowledged: change.Acknowledged, Attempts: attempt}, nil
		}

		commitSHA, err := p.commitChange(ctx, head, change)
		if err != nil {
			return Publication{}, err
		}

		err = p.API.updateDataRef(ctx, commitSHA)
		if err == nil {
			return Publication{Base: head, CommitSHA: commitSHA, Acknowledged: change.Acknowledged, Attempts: attempt}, nil
		}

		lastErr = err

		confirmed, confirmedHead, confirmErr := p.confirm(ctx, events, change.Cursor)
		if confirmErr != nil {
			return Publication{}, confirmErr
		}

		if confirmed {
			return Publication{Base: confirmedHead, CommitSHA: confirmedHead.CommitSHA, Acknowledged: change.Acknowledged, Attempts: attempt}, nil
		}

		if !isStatus(err, http.StatusConflict, http.StatusUnprocessableEntity) && attempt < attempts {
			if err := sleepContext(ctx, p.retryDelay(attempt)); err != nil {
				return Publication{}, err
			}
		}
	}

	return Publication{}, fmt.Errorf("%w: %w", ErrPublicationNotConfirmed, lastErr)
}

// Drain loads the durable cursor, collects every retained envelope and commits
// the results and next cursor together.
func (p *Publisher) Drain(ctx context.Context, collector Collector) (Publication, error) {
	if p.API == nil {
		return Publication{}, errPublisherAPI
	}

	head, err := p.API.currentHead(ctx)
	if err != nil {
		return Publication{}, err
	}

	state, err := p.API.Load(ctx, head, nil)
	if err != nil {
		return Publication{}, err
	}

	collected, err := collector.Collect(ctx, state.Cursor)
	if err != nil {
		return Publication{}, err
	}

	return p.publishWithQuarantine(ctx, collected.Events, collected.Quarantined, collected.Cursor, collected.Backlog, true)
}

func publicationBacklogEqual(left, right *databranch.PublicationBacklog) bool {
	if left == nil || right == nil {
		return left == right
	}

	return left.OldestUnprocessedAt.Equal(right.OldestUnprocessedAt) && left.LagSeconds == right.LagSeconds &&
		left.PageLimitReached == right.PageLimitReached && left.RetentionGap == right.RetentionGap
}

// Bootstrap creates the independent data-only root commit with dashboard.json
// and no parent. It never imports legacy state and never overrides GitHub's
// App-bot author or committer identity.
func (p *Publisher) Bootstrap(ctx context.Context) (Publication, error) {
	if p.API == nil {
		return Publication{}, errPublisherAPI
	}

	_, err := p.API.currentHead(ctx)
	if err == nil {
		return Publication{}, ErrBranchExists
	}

	if !errors.Is(err, ErrNoDataBranch) {
		return Publication{}, err
	}

	options := p.Options.withDefaults()
	dashboard := EmptyDashboard(options.ApplicationVersion, options.Now().UTC())

	encoded, err := dashboard.Encode()
	if err != nil {
		return Publication{}, err
	}

	treeSHA, err := p.API.createTree(ctx, "", []Record{{Path: databranch.DashboardPath, Content: encoded}})
	if err != nil {
		return Publication{}, err
	}

	commitSHA, err := p.API.createCommit(ctx, "chore(data): initialize the data branch", treeSHA, nil)
	if err != nil {
		return Publication{}, err
	}

	if err := p.API.createDataRef(ctx, commitSHA); err != nil {
		return Publication{}, err
	}

	head, err := p.API.currentHead(ctx)
	if err != nil {
		return Publication{}, err
	}

	return Publication{Base: head, CommitSHA: commitSHA, Attempts: 1}, nil
}

func (p *Publisher) commitChange(ctx context.Context, head Head, change Change) (string, error) {
	encoded, err := change.Dashboard.Encode()
	if err != nil {
		return "", err
	}

	records := append(slices.Clone(change.Records), Record{Path: databranch.DashboardPath, Content: encoded})
	if change.Cursor != nil {
		cursorRecord, err := databranch.EncodeRecord(change.Cursor)
		if err != nil {
			return "", err
		}

		records = append(records, Record{Path: publicationCursorPath, Content: cursorRecord})
	}

	slices.SortFunc(records, func(left, right Record) int { return compareString(left.Path, right.Path) })

	treeSHA, err := p.API.createTree(ctx, head.TreeSHA, records)
	if err != nil {
		return "", err
	}

	return p.API.createCommit(ctx, "chore(data): publish operation envelopes", treeSHA, []string{head.CommitSHA})
}

func (p *Publisher) confirm(ctx context.Context, events []operation.Envelope, cursor *PublicationCursor) (bool, Head, error) {
	head, err := p.API.currentHead(ctx)
	if errors.Is(err, ErrNoDataBranch) {
		return false, Head{}, nil
	}

	if err != nil {
		return false, Head{}, nil // The bounded retry will look again.
	}

	state, err := p.API.Load(ctx, head, events)
	if err != nil {
		return false, Head{}, nil
	}

	if cursor != nil && !state.Cursor.Equal(cursor) {
		return false, Head{}, nil
	}

	for _, event := range events {
		receipt, ok := state.Events[event.EventID]
		if !ok {
			return false, Head{}, nil
		}

		digest, err := databranch.EventDigest(event)
		if err != nil {
			return false, Head{}, err
		}

		if receipt.PayloadDigest != digest {
			return false, Head{}, fmt.Errorf("%w: event %s during ambiguous publication lookup", ErrEventConflict, event.EventID)
		}
	}

	return true, head, nil
}

func (p *Publisher) retryDelay(attempt int) time.Duration {
	if p.RetryDelay > 0 {
		return p.RetryDelay
	}

	return time.Duration(attempt) * 50 * time.Millisecond
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type createdGitObject struct {
	SHA string `json:"sha"`
}

func (a *GitAPI) createTree(ctx context.Context, base string, records []Record) (string, error) {
	entries := make([]struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Type string `json:"type"`
		SHA  string `json:"sha"`
	}, 0, len(records))

	for _, record := range records {
		blob, err := a.createBlob(ctx, record)
		if err != nil {
			return "", err
		}

		entries = append(entries, struct {
			Path string `json:"path"`
			Mode string `json:"mode"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		}{Path: record.Path, Mode: "100644", Type: "blob", SHA: blob})
	}

	body := struct {
		BaseTree string `json:"base_tree,omitempty"`
		Tree     any    `json:"tree"`
	}{BaseTree: base, Tree: entries}

	var created createdGitObject
	if err := a.do(ctx, http.MethodPost, a.repoPath("/git/trees"), body, &created); err != nil {
		return "", err
	}

	return created.SHA, nil
}

func (a *GitAPI) createBlob(ctx context.Context, record Record) (string, error) {
	body := struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}{Content: string(record.Content), Encoding: "utf-8"}
	if record.Binary {
		body.Content, body.Encoding = base64.StdEncoding.EncodeToString(record.Content), "base64"
	}

	var created createdGitObject
	if err := a.do(ctx, http.MethodPost, a.repoPath("/git/blobs"), body, &created); err != nil {
		return "", err
	}

	return created.SHA, nil
}

func (a *GitAPI) createCommit(ctx context.Context, message, tree string, parents []string) (string, error) {
	// Do not add author or committer fields. GitHub records and signs the App
	// installation identity when this endpoint is called with its token.
	if parents == nil {
		parents = []string{}
	}

	body := struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}{Message: message, Tree: tree, Parents: parents}

	var created createdGitObject
	if err := a.do(ctx, http.MethodPost, a.repoPath("/git/commits"), body, &created); err != nil {
		return "", err
	}

	return created.SHA, nil
}

func (a *GitAPI) updateDataRef(ctx context.Context, sha string) error {
	body := struct {
		SHA   string `json:"sha"`
		Force bool   `json:"force"`
	}{SHA: sha, Force: false}

	return a.do(ctx, http.MethodPatch, a.repoPath("/git/refs/heads/data"), body, nil)
}

func (a *GitAPI) createDataRef(ctx context.Context, sha string) error {
	body := struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}{Ref: "refs/heads/data", SHA: sha}

	return a.do(ctx, http.MethodPost, a.repoPath("/git/refs"), body, nil)
}
