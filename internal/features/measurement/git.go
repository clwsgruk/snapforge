package measurement

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var errGitCommand = errors.New("git command requires an operation")

type systemGit struct{}

func (systemGit) Run(ctx context.Context, directory string, arguments ...string) error {
	_, err := runGit(ctx, directory, arguments...)

	return err
}

func (systemGit) Output(ctx context.Context, directory string, arguments ...string) ([]byte, error) {
	return runGit(ctx, directory, arguments...)
}

func runGit(ctx context.Context, directory string, arguments ...string) ([]byte, error) {
	if len(arguments) == 0 {
		return nil, errGitCommand
	}

	command := exec.CommandContext(ctx, "git", arguments...)
	if directory != "" {
		command.Dir = directory
	}

	output, err := command.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(operation.Diagnostic(string(bytes.TrimSpace(output))))
		if detail == "" {
			return nil, fmt.Errorf("git %s: %w", arguments[0], err)
		}

		return nil, fmt.Errorf("git %s: %w: %s", arguments[0], err, detail)
	}

	return output, nil
}
