package validation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var (
	errUnsupportedValidationTool    = errors.New("unsupported validation tool")
	errUnsupportedValidationCommand = errors.New("unsupported validation command")
)

// LocalCommandRunner executes the fixed parity tools on an Actions worker. It
// never uses the legacy host-runner service. Children receive a private home
// and the small environment needed by the fixed validators.
type LocalCommandRunner struct{}

// CheckTools verifies that the required parity executables are installed.
func (LocalCommandRunner) CheckTools(_ context.Context, names []string) error {
	for _, name := range names {
		if !localValidationTool(name) {
			return fmt.Errorf("%w: %s", errUnsupportedValidationTool, name)
		}

		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("required validation tool %s: %w", name, err)
		}
	}

	return nil
}

// Run executes one fixed validation command and records its bounded public-log
// source. A non-zero process exit is a completed check, not a worker error.
func (LocalCommandRunner) Run(ctx context.Context, input Command) (int, time.Duration, error) {
	if !localValidationTool(input.Name) {
		return 1, 0, fmt.Errorf("%w: %s", errUnsupportedValidationCommand, input.Name)
	}

	started := time.Now()

	if err := os.MkdirAll(filepath.Dir(input.LogPath), 0o750); err != nil {
		return 1, 0, err
	}

	home := filepath.Join(filepath.Dir(input.LogPath), ".validation-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return 1, 0, err
	}

	root, err := os.OpenRoot(filepath.Dir(input.LogPath))
	if err != nil {
		return 1, 0, err
	}
	defer func() { _ = root.Close() }() // The log descriptor remains valid until command completion.

	log, err := root.OpenFile(filepath.Base(input.LogPath), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return 1, 0, err
	}

	command := exec.CommandContext(ctx, input.Name, input.Arguments...)
	command.Dir = input.Directory
	command.Env = localValidationEnvironment(os.Environ(), home)
	command.Stdout, command.Stderr = log, log
	runErr := command.Run()
	closeErr := log.Close()
	exitCode := 0

	if exitError, ok := errors.AsType[*exec.ExitError](runErr); ok {
		exitCode = exitError.ExitCode()
		if exitError.Exited() {
			runErr = nil
		} else {
			runErr = errors.Join(ctx.Err(), runErr)
		}
	} else if runErr != nil {
		exitCode = 1
	}

	return exitCode, time.Since(started), errors.Join(runErr, closeErr)
}

func localValidationTool(name string) bool {
	switch name {
	case "snapcraft", "craft.spread", "actionlint", "unsquashfs", "desktop-file-validate":
		return true
	default:
		return false
	}
}

func localValidationEnvironment(environment []string, home string) []string {
	result := []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https",
	}

	for _, value := range environment {
		name, _, _ := strings.Cut(value, "=")
		switch name {
		case "PATH", "LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "TERM":
			result = append(result, value)
		}
	}

	return result
}
