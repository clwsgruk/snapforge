package main

import (
	"errors"
	"io"
	"testing"
)

func TestJobRolesAreNotImplemented(t *testing.T) {
	t.Parallel()

	for _, role := range []string{"scan", "reconcile", "publish", "repair", "validate", "apply", "sweep", "measure"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()

			command := newRootCommand()
			command.SetArgs([]string{role})
			command.SetOut(io.Discard)

			err := command.Execute()
			if !errors.Is(err, errNotImplemented) || err.Error() != "snapforge "+role+": not implemented" {
				t.Fatalf("snapforge %s error = %v, want not implemented", role, err)
			}
		})
	}
}

func TestRootRejectsUnknownCommands(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"serve"}, {"scan", "extra"}} {
		command := newRootCommand()
		command.SetArgs(args)
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)

		err := command.Execute()
		if err == nil || errors.Is(err, errNotImplemented) {
			t.Errorf("snapforge %v error = %v, want a usage error", args, err)
		}
	}
}
