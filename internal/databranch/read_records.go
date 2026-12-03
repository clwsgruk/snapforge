package databranch

import (
	"context"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ContentsReader retrieves repository contents pinned to a Git SHA.
type ContentsReader interface {
	RawContents(context.Context, string, string, string) ([]byte, error)
}

func (r Reader) recordAt(ctx context.Context, client ContentsReader, sha, path string) ([]byte, error) {
	if !commitSHA.MatchString(sha) {
		return nil, fmt.Errorf("%w: expected a full commit SHA", errDataHead)
	}

	data, err := client.RawContents(ctx, r.Repository, path, sha)
	if err != nil {
		return nil, fmt.Errorf("read %s at %s: %w", path, sha, err)
	}

	return data, nil
}

// OperationAt reads the state of the specified operation at a pinned revision.
func (r Reader) OperationAt(ctx context.Context, client ContentsReader, sha, id string) (OperationRecord, error) {
	if !operation.ValidIdentifier(id) {
		return OperationRecord{}, fmt.Errorf("%w: invalid operation ID", ErrInvalidRecord)
	}

	data, err := r.recordAt(ctx, client, sha, OperationPath(id))
	if err != nil {
		return OperationRecord{}, err
	}

	record, err := DecodeOperationRecord(data)
	if err != nil {
		return OperationRecord{}, err
	}

	if record.Operation.ID != id {
		return OperationRecord{}, fmt.Errorf("%w: operation ID differs from its path", ErrInvalidRecord)
	}

	return record, nil
}

// EventAt reads one immutable publisher decision by event ID at a pinned revision.
func (r Reader) EventAt(ctx context.Context, client ContentsReader, sha, id string) (AuditRecord, error) {
	if !operation.ValidIdentifier(id) {
		return AuditRecord{}, fmt.Errorf("%w: invalid event ID", ErrInvalidRecord)
	}

	data, err := r.recordAt(ctx, client, sha, EventPath(id))
	if err != nil {
		return AuditRecord{}, err
	}

	record, err := DecodeAuditRecord(data)
	if err != nil {
		return AuditRecord{}, err
	}

	if record.EventID != id {
		return AuditRecord{}, fmt.Errorf("%w: event ID differs from its path", ErrInvalidRecord)
	}

	return record, nil
}

// ResultAt reads the exact result bound to the producing attempt, phase, and operation.
func (r Reader) ResultAt(ctx context.Context, client ContentsReader, sha string, want ResultHandoff) (ResultReceipt, error) {
	if !operation.ValidIdentifier(want.OperationID) || want.RunID <= 0 || want.RunAttempt <= 0 || want.Phase.Kind() == "" {
		return ResultReceipt{}, fmt.Errorf("%w: invalid result coordinates", ErrInvalidRecord)
	}

	data, err := r.recordAt(ctx, client, sha, want.ReceiptPath())
	if err != nil {
		return ResultReceipt{}, err
	}

	return DecodeResultReceipt(data, want)
}
