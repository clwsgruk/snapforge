// Package classification turns monitor findings into validated classifications.
package classification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/codex"
	execx "github.com/clwsgruk/snapcrafters-monitor/internal/command"
	"github.com/clwsgruk/snapcrafters-monitor/internal/diagnostic"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

func runCodex(parent context.Context, finding map[string]any, prompt string, schema []byte, options Options, store *state.Store) (map[string]any, error) {
	temporary, err := os.MkdirTemp("", "snapcrafters-classify-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temporary) }() // Best-effort cleanup cannot change the classification result.
	schemaPath := filepath.Join(temporary, "schema.json")
	outputPath := filepath.Join(temporary, "output.json")
	commandName, commandArgs := codex.Command(options.Launcher, options.Model, "--sandbox", "read-only", "--output-schema", schemaPath, "--output-last-message", outputPath, "-")
	if _, err := exec.LookPath(commandName); err != nil {
		return nil, errors.New("codex command not found")
	}
	if err := os.WriteFile(schemaPath, schema, 0o600); err != nil {
		return nil, err
	}
	findingJSON, err := json.MarshalIndent(finding, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode finding: %w", err)
	}
	input := prompt + "\n\n## Finding evidence JSON\n\n```json\n" + string(findingJSON) + "\n```\n\nReturn only the required classification JSON object.\n"
	ctx, cancel := context.WithTimeout(parent, options.Timeout)
	defer cancel()
	result, runErr := execx.Execute(ctx, commandName, commandArgs, execx.Options{
		Stdin: strings.NewReader(input), Environment: append(os.Environ(), "HOME="+options.AgentHome),
	})
	key := safe(text(finding["key"]))
	diagnosticRecord := map[string]any{"stdout": diagnostic.Render(result.Stdout), "stderr": diagnostic.Render(result.Stderr), "exit_code": result.ExitCode}
	if _, err := store.SaveDocument(parent, "classifier_diagnostic", key+":"+time.Now().UTC().Format("20060102T150405.000000000Z"), diagnosticRecord); err != nil {
		return nil, fmt.Errorf("save classifier diagnostics: %w", err)
	}
	if ctx.Err() != nil {
		return nil, errors.New("codex exited 124: timeout")
	}
	if runErr != nil {
		return nil, fmt.Errorf("codex failed: %w", runErr)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("codex failed: %s", diagnostic.RenderLimit(strings.TrimSpace(result.Stderr), 300))
	}
	record, err := readObject(outputPath)
	if err != nil {
		return nil, errors.New("codex produced no valid output")
	}
	if err := Validate(record); err != nil {
		return nil, fmt.Errorf("invalid classifier output: %w", err)
	}
	return record, nil
}
