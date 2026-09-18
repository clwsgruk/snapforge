// The snapforge command collects, classifies, and displays
// Snapcrafters workflow health.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func main() {
	runErr := run(os.Args[1:])
	if runErr != nil {
		if runErr.Error() != "" {
			fmt.Fprintln(os.Stderr, runErr)
		}

		var exitError interface{ ExitCode() int }
		if errors.As(runErr, &exitError) {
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
