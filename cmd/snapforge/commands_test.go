package main

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestWorkerRootListsSupportedCommands(t *testing.T) {
	root := newRootCommand()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	var names []string

	for _, child := range root.Commands() {
		if !child.Hidden {
			names = append(names, child.Name())
		}
	}

	want := []string{"action", "classify", "dispatch", "help", "recover", "repair", "scan", "serve-gateway", "state", "version"}
	if !slices.Equal(names, want) {
		t.Fatalf("first-level commands = %v, want %v", names, want)
	}
}

func TestWorkerCommandGroupsHideLegacyFlagsAndAcceptLegacyInvocations(t *testing.T) {
	for _, name := range []string{"scan", "repair"} {
		t.Run(name, func(t *testing.T) {
			root := newRootCommand()

			var output bytes.Buffer

			root.SetOut(&output)
			root.SetArgs([]string{name, "--help"})

			if err := root.ExecuteContext(t.Context()); err != nil {
				t.Fatalf("show group help: %v", err)
			}

			if strings.Contains(output.String(), "--normalize") || !strings.Contains(output.String(), "normalize") {
				t.Fatalf("group help = %s", output.String())
			}

			root = newRootCommand()
			root.SetArgs([]string{name, "--normalize"})

			if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "required flag") {
				t.Fatalf("legacy validation error = %v, want missing required flags", err)
			}

			root = newRootCommand()
			root.SetOut(io.Discard)
			root.SetArgs([]string{name, "unknown"})

			if err := root.ExecuteContext(t.Context()); err == nil {
				t.Fatal("unknown subcommand succeeded")
			}
		})
	}
}

func TestDispatchRequiresAnExplicitKindAndRejectsInapplicableFlags(t *testing.T) {
	for _, args := range [][]string{
		{"dispatch"},
		{"dispatch", "--kind", "all"},
		{"dispatch", "--kind", "repair", "--classification-operation-id", "classify-1"},
		{"dispatch", "--kind", "automatic-effect", "--controller-repository", "owner/repo"},
	} {
		root := newRootCommand()
		root.SetArgs(args)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)

		if err := root.ExecuteContext(t.Context()); err == nil {
			t.Errorf("snapforge %v succeeded, want error", args)
		}
	}
}
