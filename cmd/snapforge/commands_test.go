package main

import (
	"bytes"
	"slices"
	"testing"
)

func TestWorkerRootListsSupportedCommands(t *testing.T) {
	root := newRootCommand(workerDependencies{})
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	var names []string

	for _, child := range root.Commands() {
		if !child.Hidden {
			names = append(names, child.Name())
		}
	}

	want := []string{"action", "classify", "help", "repair", "scan", "state", "version"}
	if !slices.Equal(names, want) {
		t.Fatalf("first-level commands = %v, want %v", names, want)
	}
}

func TestWorkerGroupsRejectUnknownSubcommands(t *testing.T) {
	for _, name := range []string{"action", "classify", "repair", "scan", "state"} {
		t.Run(name, func(t *testing.T) {
			root := newRootCommand(workerDependencies{})
			root.SetOut(new(bytes.Buffer))
			root.SetArgs([]string{name, "unknown"})

			if err := root.ExecuteContext(t.Context()); err == nil {
				t.Fatal("unknown subcommand succeeded")
			}
		})
	}
}
