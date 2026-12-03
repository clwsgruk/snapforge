package ledger

import (
	"errors"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

const (
	// MaxRecentAudit bounds the dashboard's audit summary, not permanent records.
	MaxRecentAudit = 500
)

var (
	// ErrEventConflict reports reuse of an event, scan or classification ID with
	// a different payload.
	ErrEventConflict = errors.New("ledger event identity conflicts with its recorded payload")
	// ErrBindingConflict reports a transition that changes its operation binding.
	ErrBindingConflict = errors.New("operation transition changes its immutable binding")
)

func putRecord(changes map[string]Record, path string, value any) error {
	encoded, err := databranch.EncodeRecord(value)
	if err != nil {
		return err
	}

	changes[path] = Record{Path: path, Content: encoded}

	return nil
}
