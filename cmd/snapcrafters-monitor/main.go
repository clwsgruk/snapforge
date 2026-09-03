// The snapcrafters-monitor command collects, classifies, and displays
// Snapcrafters workflow health.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if err.Error() != "" {
			fmt.Fprintln(os.Stderr, err)
		}
		var exitError interface{ ExitCode() int }
		if errors.As(err, &exitError) {
			os.Exit(exitError.ExitCode())
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	command := newRootCommand()
	command.SetArgs(args)
	command.SetIn(os.Stdin)
	command.SetOut(os.Stdout)
	command.SetErr(os.Stderr)
	return command.Execute()
}

type commandError struct {
	message string
	code    int
}

func (e commandError) Error() string { return e.message }
func (e commandError) ExitCode() int { return e.code }

func usageError(message string) error {
	return commandError{message: message, code: 2}
}

func noArgs(command *cobra.Command, args []string) error {
	if len(args) != 0 {
		return usageError(fmt.Sprintf("%s: accepts no arguments", command.Name()))
	}
	return nil
}

func onePath(kind string) cobra.PositionalArgs {
	return func(command *cobra.Command, args []string) error {
		if len(args) != 1 {
			return usageError(fmt.Sprintf("%s: one %s path is required", command.Name(), kind))
		}
		return nil
	}
}
