package main

import (
	"errors"
	"io"
	"testing"

	"github.com/clwsgruk/snapforge/internal/dashboard"
)

func TestDashboardRequiresConfig(t *testing.T) {
	t.Parallel()

	command := newRootCommand()
	command.SetArgs(nil)
	command.SetOut(io.Discard)

	err := command.Execute()
	if !errors.Is(err, dashboard.ErrConfig) {
		t.Fatalf("snapforge-dashboard error = %v, want config error", err)
	}
}
