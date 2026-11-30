// The snapforge-dashboard command serves the local operator dashboard from
// the snapshot on the controller repository's data branch.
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
