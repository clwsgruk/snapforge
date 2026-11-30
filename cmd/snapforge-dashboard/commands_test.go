package main

import (
	"errors"
	"io"
	"testing"
)

func TestDashboardRequiresConfig(t *testing.T) {
	t.Parallel()

	command := newRootCommand()
	command.SetArgs(nil)
	command.SetOut(io.Discard)

	err := command.Execute()
	if !errors.Is(err, errConfig) {
		t.Fatalf("snapforge-dashboard error = %v, want config error", err)
	}
}
