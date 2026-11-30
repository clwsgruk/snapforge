package ledger

import (
	"context"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// Head identifies the refs/heads/data commit a reduction is based on.
type Head struct {
	CommitSHA string
	TreeSHA   string
}

// Record is one file written to the data branch, at a path chosen by the
// reducer rather than by the producer of an event.
type Record struct {
	Path    string
	Content []byte
}

// Change is the content of one publisher commit: the changed records, the
// regenerated projection and the event IDs the commit acknowledges.
type Change struct {
	Records      []Record
	Dashboard    snapshot.Dashboard
	Acknowledged []string
}

// Reducer folds validated envelopes not yet seen at head into one Change.
// Envelopes already recorded with the same event ID and digest are
// acknowledged without new records; a conflicting payload for a known event
// ID is an error. Reduce has no side effects outside its result.
type Reducer interface {
	Reduce(ctx context.Context, head Head, events []operation.Envelope) (Change, error)
}
