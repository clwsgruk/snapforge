package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/go-json-experiment/json/jsontext"
)

var (
	errInvalidOutputFile = errors.New("output must be a bounded regular file")
	errOutputTooLarge    = errors.New("output exceeds byte limit")
	errSymlinkDirectory  = errors.New("directory must not contain symlink components")
	errInvalidDirectory  = errors.New("path must identify an existing directory")
)

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	// Verify the opened descriptor, not a preceding path lookup. NONBLOCK and
	// NOFOLLOW prevent a substituted FIFO or symlink from stalling or escaping
	// the bounded regular-file read.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // A completed read determines the result.

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%w: %s", errInvalidOutputFile, name)
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s (maximum %d bytes)", errOutputTooLarge, name, limit)
	}

	return data, nil
}

func providerResult(directory string, key []byte, task Task) (Result, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Result{}, &stageFailure{stage: "agent-output-directory", cause: err}
	}
	defer func() { _ = root.Close() }() // The bounded result is copied before return.

	result, resultErr := readResult(root, key, task)

	usageData, err := readRegular(root, "usage.json", 16<<10)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Result{}, &stageFailure{stage: "agent-usage-read", cause: err}
	}

	if err == nil {
		usage, decodeErr := decodeUsage(usageData)
		if decodeErr != nil {
			return Result{}, &stageFailure{stage: "agent-usage-contract", cause: decodeErr}
		}

		result.Model, result.InputTokens, result.OutputTokens = usage.Model, usage.InputTokens, usage.OutputTokens
	}

	return result, resultErr
}

func readResult(root *os.Root, key []byte, task Task) (Result, error) {
	data, err := readRegular(root, "result.json", 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, &stageFailure{stage: "agent-result-missing", cause: err}
	}

	if err != nil {
		return Result{}, &stageFailure{stage: "agent-result-read", cause: err}
	}

	if len(key) > 0 && bytes.Contains(data, key) {
		return Result{}, ErrProviderOutputCredential
	}

	result, err := decodeMaintenanceResult(data)
	if err != nil {
		return Result{}, &stageFailure{stage: "agent-result-contract", cause: err}
	}

	if !operation.ValidResultContract(task.OutputContract) {
		return Result{}, errUnsupportedContract
	}

	if task.OutputContract == operation.LegacyResultContract {
		return result, nil
	}

	if result.Status == ResultProviderRefusal || result.Status == ResultProviderUnavailable {
		var envelope map[string]string
		if !jsontext.Value(data).IsValid() || json.Unmarshal(data, &envelope) != nil || len(envelope) != 2 || envelope["summary"] != "The model provider did not produce a candidate." || envelope["status"] != result.Status {
			return Result{}, &stageFailure{stage: "agent-result-contract", cause: errResultStatus}
		}
	} else {
		answer, valid := operation.CheckAnswer(task.Purpose, data, key)
		if !valid {
			return Result{}, &stageFailure{stage: "agent-result-contract", cause: resultDiagnostic("result.json does not match the required result schema")}
		}

		result.publicAnswer, result.validatedFor = answer, task.Purpose
	}

	return result, nil
}

func createOutput(directory, name string) (*os.File, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }() // Open files retain their own descriptors.

	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
}

func realDirectory(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || resolved != absolute {
		return "", errSymlinkDirectory
	}

	info, err := os.Lstat(absolute)
	if err != nil || !info.IsDir() {
		return "", errInvalidDirectory
	}

	return absolute, nil
}
