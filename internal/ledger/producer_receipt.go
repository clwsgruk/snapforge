package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var errProducerReceipt = errors.New("producer event was not confirmed")

// ProducerReceipt binds a publication gate to one event and its producing run.
// Apply receipts may name a reusable workflow while retaining the caller's run ID.
type ProducerReceipt struct {
	EventID    string
	Repository string
	RunID      int64
	RunAttempt int
}

// Validate checks that the receipt binding identifies a safe audit path and an
// exact run attempt before the caller consults GitHub.
func (p ProducerReceipt) Validate() error {
	if !operation.ValidIdentifier(p.EventID) || !operation.ValidRepository(p.Repository) ||
		p.RunID <= 0 || p.RunAttempt <= 0 {
		return fmt.Errorf("%w: invalid event ID, controller repository, run ID, or run attempt", errProducerReceipt)
	}

	return nil
}

// ReceiptContents reads immutable records from a verified data revision.
type ReceiptContents interface {
	RawContents(ctx context.Context, repository, path, ref string) ([]byte, error)
}

// Confirm checks whether an exact producer receipt was accepted at the trusted
// data SHA supplied by the caller. Acknowledged but ignored events fail this gate.
func (p ProducerReceipt) Confirm(ctx context.Context, client ReceiptContents, sha string) error {
	if err := p.Validate(); err != nil {
		return err
	}

	data, err := client.RawContents(ctx, p.Repository, auditIndexPath(p.EventID), sha)
	if err != nil {
		return fmt.Errorf("%w: read audit receipt for %s: %w", errProducerReceipt, p.EventID, err)
	}

	record, err := DecodeAuditRecord(data)
	if err != nil {
		return fmt.Errorf("%w: decode audit receipt for %s: %w", errProducerReceipt, p.EventID, err)
	}

	run := record.Entry.Run
	if !record.Accepted || record.EventID != p.EventID || run == nil ||
		run.Repository != p.Repository || run.ID != p.RunID || run.Attempt != p.RunAttempt {
		return fmt.Errorf("%w: %s is not an accepted receipt for run %d attempt %d",
			errProducerReceipt, p.EventID, p.RunID, p.RunAttempt)
	}

	return nil
}
