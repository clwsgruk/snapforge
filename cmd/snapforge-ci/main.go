// The snapforge-ci command checks and publishes repository release artifacts.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func main() {
	command := newRootCommand()

	err := command.Execute()
	if err != nil {
		for line := range strings.SplitSeq(err.Error(), "\n") {
			_, _ = fmt.Fprintln(os.Stderr, "snapforge-ci:", operation.Diagnostic(line)) // Diagnostics are best effort on process exit.
		}

		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	command := &cobra.Command{
		Use:           "snapforge-ci",
		Short:         "Run Snapforge source-built CI tooling",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	command.CompletionOptions.DisableDefaultCmd = true
	command.AddCommand(newReleaseCommand(), newCheckActionPinsCommand())

	return command
}
