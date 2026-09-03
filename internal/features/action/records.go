package action

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/diagnostic"
	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
	"github.com/clwsgruk/snapcrafters-monitor/internal/jsonfile"
)

func baseRecord(plan map[string]any, mode Mode, status, message, endpoint string) map[string]any {
	record := map[string]any{
		"schema_version": 1, "dedupe_key": text(plan["dedupe_key"]), "repo": text(plan["repo"]),
		"action": text(plan["action"]), "mode": string(mode), "status": status,
		"recorded_at": time.Now().UTC().Truncate(time.Second).Format(time.RFC3339), "message": sanitize(message),
	}
	if endpoint == "" {
		endpoint = text(plan["api_endpoint"])
	}
	if endpoint != "" {
		record["api_endpoint"] = endpoint
	}
	for _, key := range []string{"run_url", "url", "workflow_path", "workflow_id", "workflow_state", "workflow_role", "run_id", "issue_number", "issue_url"} {
		if value, exists := plan[key]; exists {
			record[key] = value
		}
	}
	return record
}

func writeRejected(stateDir string, plan map[string]any, mode Mode, rejection error) error {
	if text(plan["dedupe_key"]) == "" || text(plan["repo"]) == "" || text(plan["action"]) == "" {
		return nil
	}
	return writeRecord(stateDir, baseRecord(plan, mode, "rejected", rejection.Error(), ""))
}

func writeRecord(stateDir string, record map[string]any) error {
	actionsDir := filepath.Join(stateDir, "actions")
	if err := os.MkdirAll(actionsDir, 0o750); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(stateDir, ".lock"), os.O_CREATE|os.O_RDWR, 0o640)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }() // Closing a read-only lock file cannot affect persisted data.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) //nolint:errcheck
	path := filepath.Join(actionsDir, "action-"+safeName(text(record["dedupe_key"]))+".json")
	existing, err := readOptionalObject(path)
	if err != nil {
		return err
	}
	if text(existing["status"]) != "succeeded" || text(record["status"]) == "succeeded" {
		if err := writeJSON(path, record); err != nil {
			return err
		}
	}
	ledger, err := os.OpenFile(filepath.Join(stateDir, "actions.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(ledger).Encode(record); err != nil {
		return errors.Join(err, ledger.Close())
	}
	syncErr := ledger.Sync()
	closeErr := ledger.Close()
	return errors.Join(syncErr, closeErr)
}

// PersistRecord writes record to the action history in stateDir.
func PersistRecord(stateDir string, record map[string]any) error {
	return writeRecord(stateDir, record)
}

// HasPriorSuccess reports whether dedupeKey has a successful action record.
func HasPriorSuccess(stateDir, dedupeKey string) (bool, error) {
	return priorSuccess(stateDir, dedupeKey)
}

func writeJSON(path string, value any) error {
	return jsonfile.Write(path, value, 0o640)
}

// LoadPlan reads an action plan from path, or from stdin when path is "-".
func LoadPlan(path string, stdin io.Reader) (map[string]any, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid ACTION_PLAN_JSON: %s", errorKind(err))
	}
	var plan map[string]any
	if json.Unmarshal(data, &plan) != nil {
		return nil, errors.New("invalid ACTION_PLAN_JSON: JSONDecodeError")
	}
	if plan == nil {
		return nil, errors.New("ACTION_PLAN_JSON must be a JSON object")
	}
	return plan, nil
}

func readOptionalObject(path string) (map[string]any, error) {
	var value map[string]any
	if err := jsonfile.Read(path, &value); errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	} else if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, fmt.Errorf("decode %s: expected JSON object", filepath.Base(path))
	}
	return value, nil
}

func classification(plan map[string]any) map[string]any {
	value, _ := plan["classification"].(map[string]any)
	return value
}

func requiredString(value map[string]any, key string) (string, error) {
	result, ok := value[key].(string)
	if !ok || strings.TrimSpace(result) == "" {
		return "", fmt.Errorf("missing required string field: %s", key)
	}
	return result, nil
}

func text(value any) string {
	if value == nil {
		return ""
	}
	if number, ok := value.(float64); ok && number == float64(int64(number)) {
		return strconv.FormatInt(int64(number), 10)
	}
	return fmt.Sprint(value)
}

func number(value any, fallback int) int {
	switch current := value.(type) {
	case float64:
		return int(current)
	case int:
		return current
	default:
		return fallback
	}
}

func anyList(value any) []any {
	items, _ := value.([]any)
	return items
}

func stringList(value any) []string {
	items := anyList(value)
	result := make([]string, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok {
			result = append(result, value)
		}
	}
	return result
}

func hasUpdateScriptFlakeEvidence(evidence []string) bool {
	if len(evidence) == 0 || failure.HasDeterministicEvidence(evidence) {
		return false
	}
	step := false
	for _, line := range evidence {
		step = step || updateStepPattern.MatchString(normalizeEvidence(line))
	}
	text := strings.ToLower(strings.Join(evidence, " "))
	setVersionFailure := strings.Contains(text, "snapcraftctl set-version") && failure.ContainsAny(text, []string{"failed", "failure", "not called", "never called"})
	return step && strings.Contains(text, "process completed with exit code 1") && !setVersionFailure
}

func normalizeEvidence(value string) string {
	return strings.NewReplacer("\u00a0", " ", "\u2007", " ", "\u202f", " ").Replace(value)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func safeName(value string) string {
	value = strings.Trim(unsafeName.ReplaceAllString(value, "-"), "-")
	if value == "" {
		return "unknown"
	}
	if len(value) > 160 {
		return value[:160]
	}
	return value
}

func sanitize(value string) string {
	return diagnostic.Render(strings.TrimSpace(value))
}

func errorKind(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "FileNotFoundError"
	}
	return "OSError"
}
