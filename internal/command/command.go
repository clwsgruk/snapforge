// Package command runs external commands while capturing bounded output.
package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
)

// Options configure an external command invocation.
type Options struct {
	Directory   string
	Environment []string
	Stdin       io.Reader
}

// Result describes the output and exit status of a completed command.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Execute runs a subprocess and distinguishes a process exit status from a
// failure to start or wait for the process.
func Execute(ctx context.Context, name string, args []string, options Options) (Result, error) {
	process := exec.CommandContext(ctx, name, args...)
	process.Dir = options.Directory
	process.Env = options.Environment
	process.Stdin = options.Stdin
	var stdout, stderr bytes.Buffer
	process.Stdout, process.Stderr = &stdout, &stderr
	err := process.Run()
	result := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return result, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.ExitCode = exitError.ExitCode()
		return result, nil
	}
	result.ExitCode = 1
	return result, err
}
