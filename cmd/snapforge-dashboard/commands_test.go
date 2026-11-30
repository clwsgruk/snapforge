package main

import (
	"errors"
	"io"
	"testing"
)

func TestDashboardIsNotImplemented(t *testing.T) {
	t.Parallel()

	command := newRootCommand()
	command.SetArgs([]string{"--config", "dashboard.yaml"})
	command.SetOut(io.Discard)

	err := command.Execute()
	if !errors.Is(err, errNotImplemented) {
		t.Fatalf("snapforge-dashboard error = %v, want not implemented", err)
	}
}
