// The snapforge command is the GitHub Actions worker. Each subcommand performs
// one job role and wires only the dependencies that role uses.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func main() {
	command := newRootCommand()
	command.SetArgs(os.Args[1:])

	err := command.Execute()
	if err != nil {
		reportError(os.Stderr, err)
		os.Exit(1)
	}
}

func reportError(writer io.Writer, err error) {
	_, _ = fmt.Fprintln(writer, operation.Diagnostic(err.Error())) // Process exit is already decided; stderr reporting is best effort.
}
