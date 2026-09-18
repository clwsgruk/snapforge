package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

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

	return outputDirectory, providerDirectory, nil
}
