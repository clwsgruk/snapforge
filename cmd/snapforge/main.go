// The snapforge command is the GitHub Actions worker. Each subcommand performs
// one job role and wires only the dependencies that role uses.
package main

import (
	"fmt"
	"os"
)

func main() {
	command := newRootCommand()
	command.SetArgs(os.Args[1:])

	err := command.Execute()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
