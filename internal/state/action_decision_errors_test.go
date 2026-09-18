package state

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var (
	errDecisionCountUnavailable = errors.New("driver cannot report action update count")
	errUnexpectedDecisionQuery  = errors.New("unexpected query in action result fixture")
)

func TestDecideActionItemPreservesDriverCountError(t *testing.T) {
	store := &Store{db: sql.OpenDB(decisionCountConnector{})}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close() failed: %v", err)
		}
	})

	_, err := store.DecideActionItem(t.Context(), harness.Decision{ActionID: "action", State: harness.ActionApproved, Actor: "operator", Nonce: "nonce", BindingHash: "binding"})
	if !errors.Is(err, errDecisionCountUnavailable) {
		t.Errorf("DecideActionItem() error = %v, want driver count error", err)
	}

	if errors.Is(err, errStaleActionItem) {
		t.Errorf("driver count error misclassified as stale input: %v", err)
	}
}

// This driver exposes the database/sql result-error path without introducing a
// mockable database interface into Store. Only the decision update can execute.
type decisionCountConnector struct{}

func (decisionCountConnector) Connect(context.Context) (driver.Conn, error) {
	return decisionCountConnection{}, nil
}
func (decisionCountConnector) Driver() driver.Driver { return decisionCountDriver{} }

type decisionCountDriver struct{}

func (decisionCountDriver) Open(string) (driver.Conn, error) { return decisionCountConnection{}, nil }

type decisionCountConnection struct{}

func (decisionCountConnection) Prepare(string) (driver.Stmt, error) {
	return nil, errUnexpectedDecisionQuery
}
func (decisionCountConnection) Close() error              { return nil }
func (decisionCountConnection) Begin() (driver.Tx, error) { return decisionCountTransaction{}, nil }
func (decisionCountConnection) ExecContext(_ context.Context, query string, arguments []driver.NamedValue) (driver.Result, error) {
	if !strings.HasPrefix(query, "UPDATE action_items SET ") || len(arguments) != 8 {
		return nil, errUnexpectedDecisionQuery
	}

	return decisionCountResult{}, nil
}

type decisionCountTransaction struct{}

func (decisionCountTransaction) Commit() error   { return nil }
func (decisionCountTransaction) Rollback() error { return nil }

type decisionCountResult struct{}

func (decisionCountResult) LastInsertId() (int64, error) { return 0, nil }
func (decisionCountResult) RowsAffected() (int64, error) { return 0, errDecisionCountUnavailable }
