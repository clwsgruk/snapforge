package ledger

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var fullCommitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func validCommitSHA(sha string) bool { return fullCommitSHA.MatchString(sha) }

// PublishResult authenticates one trusted job handoff and commits it atomically
// with its immutable receipt. Retrying a confirmed handoff uses the data branch
// even when the artifact has since expired.
func (p *Publisher) PublishResult(ctx context.Context, handoff databranch.ResultHandoff) (databranch.ResultReceipt, error) {
	if err := handoff.Validate(); err != nil {
		return databranch.ResultReceipt{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
	}

	if p.API == nil || p.VerifyHead == nil {
		return databranch.ResultReceipt{}, errPublisherAPI
	}

	var result directResult

	return atVerifiedHead(ctx, p, func(head Head) (databranch.ResultReceipt, bool, error) {
		receipt, found, err := p.API.findResultReceipt(ctx, head, handoff)
		if found || err != nil {
			return receipt, false, err
		}

		if result.event.EventID == "" {
			result, err = p.readDirectResult(ctx, handoff)
			if err != nil {
				return databranch.ResultReceipt{}, false, err
			}
		}

		receipt, err = p.commitDirectResult(ctx, head, handoff, result)

		return receipt, receipt.CommitSHA == "", err
	})
}

func (p *Publisher) directHead(ctx context.Context) (Head, error) {
	head, err := p.API.currentHead(ctx)
	if err != nil {
		return Head{}, err
	}

	if err := p.VerifyHead(ctx, head.CommitSHA); err != nil {
		return Head{}, fmt.Errorf("verify data head: %w", err)
	}

	return head, nil
}

func (p *Publisher) maxAttempts() int {
	if p.Attempts > 0 {
		return p.Attempts
	}

	return 8
}

func (p *Publisher) readDirectResult(ctx context.Context, handoff databranch.ResultHandoff) (directResult, error) {
	run, err := p.API.verifyDirectRun(ctx, handoff)
	if err != nil {
		return directResult{}, err
	}

	data, err := p.API.directArtifact(ctx, handoff)
	if err != nil {
		return directResult{}, err
	}

	return readDirectArchive(data, handoff, run)
}

func (p *Publisher) commitDirectResult(ctx context.Context, head Head, handoff databranch.ResultHandoff, result directResult) (databranch.ResultReceipt, error) {
	var pinInventory bool

	if stage := result.event.Staging; stage != nil && stage.Proposal != nil {
		var err error

		result.stagedCandidate, err = p.API.verifiedStagedCandidate(ctx, head, result.event)
		if err != nil {
			return databranch.ResultReceipt{}, err
		}
	}

	if scan := result.event.ScanResult; scan != nil {
		var err error

		pinInventory, err = p.API.checkDirectInventory(ctx, head, handoff.RunID, *scan)
		if err != nil {
			return databranch.ResultReceipt{}, err
		}
	}

	base, err := p.loadForRun(ctx, head, result.createdAt, []operation.Envelope{result.event})
	if err != nil {
		return databranch.ResultReceipt{}, err
	}

	run := result.event.Run
	if run.Workflow == operation.MonitorWorkflow && base.ActiveMonitors[run.ID].Attempt < run.Attempt {
		result.monitorCompleted, err = p.API.monitorCompleted(ctx, head, *run)
		if err != nil {
			return databranch.ResultReceipt{}, err
		}
	}

	change, receipt, err := applyDirectResult(base, handoff, result, pinInventory, p.Options)
	if err != nil {
		return databranch.ResultReceipt{}, err
	}

	receipt.CommitSHA, err = p.advance(ctx, head, change, nil)

	return receipt, err
}

// loadForRun binds each new transaction to the current data history. Receipts
// at the verified head already belong to that history and can be returned directly.
func (p *Publisher) loadForRun(ctx context.Context, head Head, createdAt time.Time, events []operation.Envelope) (State, error) {
	state, err := p.API.Load(ctx, head, events)
	if err != nil {
		return State{}, err
	}

	if createdAt.IsZero() || createdAt.Before(state.Dashboard.InitializedAt) {
		return State{}, fmt.Errorf("%w: start a fresh Actions run for this data branch", ErrArtifactBinding)
	}

	return state, nil
}
