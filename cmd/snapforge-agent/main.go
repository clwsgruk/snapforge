// Command snapforge-agent is the single-use runtime in the Snapforge agent image.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/clwsgruk/snapforge/internal/agentruntime"
)

var releaseVersion = "dev"

const help = `Usage: snapforge-agent run | version | help

  run      Launch OpenCode with the mounted task and rendered prompt.
  version  Print the controller revision used to build this image.

MAINTENANCE_TASK defaults to /output/task.json.
MAINTENANCE_OUTPUT defaults to /output and contains prompt.txt and private attempt output.
SNAPFORGE_OPENCODE_CONFIG defaults to /etc/opencode/opencode.json.
SNAPFORGE_OPENROUTER_KEY_FILE defaults to /run/agent-credentials/openrouter.
`

func main() {
	os.Exit(command(os.Args[1:], os.Stdout, os.Stderr))
}

func command(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) ||
		(len(args) == 2 && ((args[0] == "help" && args[1] == "run") || (args[0] == "run" && args[1] == "--help"))) {
		_, _ = io.WriteString(stdout, help)

		return 0
	}

	if len(args) == 1 {
		switch args[0] {
		case "version":
			_, _ = fmt.Fprintln(stdout, releaseVersion)

			return 0
		case "run":
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			return agentruntime.Run(ctx, stderr)
		}
	}

	_, _ = io.WriteString(stderr, help)

	return 64
}
