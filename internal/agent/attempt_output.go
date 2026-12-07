package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var errValidatorFeedbackTooLarge = errors.New("validator feedback exceeds 64 KiB")

// prepareAttemptOutput allocates fresh host and provider directories and writes
// the task into provider output. Attempt directories survive failures and retries
// so existing logs and partial artifacts are never overwritten.
func prepareAttemptOutput(outputDirectory string, task Task) (string, string, error) {
	outputDirectory, err := os.MkdirTemp(outputDirectory, "attempt-")
	if err != nil {
		return "", "", fmt.Errorf("create trusted attempt output: %w", err)
	}
	// Keep the inherited shared group on files created by the host runner,
	// whose primary group differs from the application's maintenance group.
	if err := os.Chmod(outputDirectory, 0o770|os.ModeSetgid); err != nil {
		return "", "", fmt.Errorf("set trusted attempt output permissions: %w", err)
	}

	providerDirectory, err := os.MkdirTemp(outputDirectory, "provider-")
	if err != nil {
		return "", "", fmt.Errorf("create isolated provider output: %w", err)
	}

	if err := os.Chmod(providerDirectory, 0o770); err != nil {
		return "", "", fmt.Errorf("set provider output permissions: %w", err)
	}

	taskJSON, err := json.Marshal(task)
	if err != nil {
		return "", "", fmt.Errorf("encode agent task: %w", err)
	}

	if err := os.WriteFile(filepath.Join(providerDirectory, "task.json"), taskJSON, 0o640); err != nil {
		return "", "", fmt.Errorf("write agent task: %w", err)
	}

	prompt := agentMessages{Instructions: instructionsFor(task.Purpose)}
	if err := os.WriteFile(filepath.Join(providerDirectory, "prompt.txt"), []byte(prompt.user(taskJSON)), 0o640); err != nil {
		return "", "", fmt.Errorf("write agent prompt: %w", err)
	}

	if err := copyAttemptFeedback(providerDirectory, task.Feedback); err != nil {
		return "", "", err
	}

	return outputDirectory, providerDirectory, nil
}

func copyAttemptFeedback(providerDirectory string, feedback *Feedback) error {
	if feedback == nil {
		return nil
	}

	if feedback.PatchPath != "" {
		source, err := os.OpenRoot(filepath.Dir(feedback.PatchPath))
		if err != nil {
			return fmt.Errorf("open previous candidate patch: %w", err)
		}

		patch, readErr := readRegular(source, filepath.Base(feedback.PatchPath), 16<<20)

		closeErr := source.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return fmt.Errorf("read previous candidate patch: %w", err)
		}

		if err := writeAttemptFeedback(providerDirectory, "previous.patch", patch); err != nil {
			return err
		}
	}

	if len(feedback.Diagnostics) > 0 {
		text := strings.Join(feedback.Diagnostics, "\n\n") + "\n"
		if len(text) > 64<<10 {
			return errValidatorFeedbackTooLarge
		}

		if err := writeAttemptFeedback(providerDirectory, "diagnostics.txt", []byte(text)); err != nil {
			return err
		}
	}

	return nil
}

func writeAttemptFeedback(directory, name string, data []byte) error {
	file, err := createOutput(directory, name)
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}

	_, writeErr := file.Write(data)

	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}

	return nil
}

// The corrective invocation receives its own clean output mount. Only the bounded
// rejected result and host-generated reason accompany the existing worktree.
func prepareResultCorrection(directory, previous, diagnostic string) error {
	if err := writeAttemptFeedback(directory, "result-error.txt", []byte(diagnostic)); err != nil {
		return err
	}

	root, err := os.OpenRoot(previous)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	data, err := readRegular(root, "result.json", 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	return writeAttemptFeedback(directory, "previous-result.json", data)
}
