// The snapforge-dashboard command serves the local operator dashboard from
// the snapshot on the controller repository's data branch.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	os.Exit(commandExitCode())
}

func commandExitCode() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	command := newRootCommand()
	command.SetArgs(os.Args[1:])

	err := command.ExecuteContext(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}
