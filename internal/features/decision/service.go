package decision

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/jsonfile"
)

// Result contains a planned action, its path, and cache status.
type Result struct {
	Plan   map[string]any
	Path   string
	Reused bool
}

// DecideFile reads a classification and persists its guarded action plan.
func DecideFile(classificationPath, stateDir string, reuseCache bool) (Result, error) {
	if err := os.MkdirAll(filepath.Join(stateDir, "actions"), 0o750); err != nil {
		return Result{}, err
	}
	state, err := readOptionalObject(filepath.Join(stateDir, "state.json"))
	if err != nil {
		return Result{}, fmt.Errorf("load decision state: %w", err)
	}
	now := domainTime(state["now"])
	data, err := os.ReadFile(classificationPath)
	var classification any
	var plan map[string]any
	if err != nil || json.Unmarshal(data, &classification) != nil {
		kind := "JSONDecodeError"
		if err != nil {
			kind = errorKind(err)
		}
		plan = map[string]any{"repo": "unknown", "action": "dashboard-only", "dashboard_state": "invalid-classification-json", "dedupe_key": "classification-invalid:malformed-json", "reason": "classification JSON is malformed or unreadable: " + kind, "classification": map[string]any{"class": "invalid", "confidence": "low", "safe_to_automate": false, "recommended_action": "dashboard-only", "evidence": []string{}}}
	} else if invalid := InvalidClassificationPlan(classification); invalid != nil {
		plan = invalid
	} else {
		mapping := classification.(map[string]any)
		fingerprint, err := planFingerprint(mapping, state)
		if err != nil {
			return Result{}, err
		}
		if reuseCache {
			cachedPath, cacheErr := cachedPlanPath(stateDir, fingerprint)
			if cacheErr != nil {
				return Result{}, cacheErr
			}
			if cachedPath != "" {
				cached, readErr := readOptionalObject(cachedPath)
				if readErr != nil {
					return Result{}, readErr
				}
				if reusableAction(cached["action"]) {
					return Result{Plan: cached, Path: cachedPath, Reused: true}, nil
				}
			}
		}
		blocked, historyErr := blockedDedupeKeys(stateDir, state)
		if historyErr != nil {
			return Result{}, fmt.Errorf("load action history: %w", historyErr)
		}
		plan = BuildActionPlan(mapping, state, now, func(key string) bool { return blocked[key] })
		ApplyPlanDefaults(plan, classification, classificationPath, now)
		path, writeErr := writePlan(stateDir, plan)
		if writeErr == nil && reuseCache && reusableAction(plan["action"]) {
			writeErr = writePlanCache(stateDir, fingerprint, path)
		}
		return Result{Plan: plan, Path: path}, writeErr
	}
	ApplyPlanDefaults(plan, classification, classificationPath, now)
	path, err := writePlan(stateDir, plan)
	return Result{Plan: plan, Path: path}, err
}

func planFingerprint(classification, state map[string]any) (string, error) {
	payload, err := json.Marshal([]any{classification, state})
	if err != nil {
		return "", fmt.Errorf("encode action-plan fingerprint: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(payload)), nil
}

func reusableAction(value any) bool {
	action := fmt.Sprint(value)
	return action == "dashboard-only" || action == "notify" || action == "remediation-pr-needed"
}

func cachedPlanPath(stateDir, fingerprint string) (string, error) {
	cache, err := readOptionalObject(filepath.Join(stateDir, "cache.json"))
	if err != nil {
		return "", err
	}
	plans, _ := cache["action_plans"].(map[string]any)
	path, _ := plans[fingerprint].(string)
	if path == "" {
		return "", nil
	}
	if _, err := os.Stat(path); err != nil {
		return "", nil
	}
	return path, nil
}

func writePlanCache(stateDir, fingerprint, planPath string) error {
	path := filepath.Join(stateDir, "cache.json")
	cache, err := readOptionalObject(path)
	if err != nil {
		return err
	}
	plans, ok := cache["action_plans"].(map[string]any)
	if !ok {
		plans = map[string]any{}
		cache["action_plans"] = plans
	}
	plans[fingerprint] = planPath
	return jsonfile.Write(path, cache, 0o640)
}

func writePlan(stateDir string, plan map[string]any) (string, error) {
	repo := strings.TrimPrefix(fmt.Sprint(plan["repo"]), "snapcrafters/")
	action := fmt.Sprint(plan["action"])
	identity := fmt.Sprint(plan["dedupe_key"])
	hash := sha256.Sum256([]byte(identity))
	path := filepath.Join(stateDir, "actions", fmt.Sprintf("action-plan-%s-%s-%x.json", fileName(repo), fileName(action), hash[:8]))
	if err := jsonfile.Write(path, plan, 0o640); err != nil {
		return "", err
	}
	return path, nil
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

func blockedDedupeKeys(stateDir string, state map[string]any) (map[string]bool, error) {
	blocked := map[string]bool{}
	if actions, ok := state["actions"].([]any); ok {
		for _, value := range actions {
			if action, ok := value.(map[string]any); ok && blocksDuplicate(action["status"]) {
				blocked[fmt.Sprint(action["dedupe_key"])] = true
			}
		}
	}
	entries, err := os.ReadDir(filepath.Join(stateDir, "actions"))
	if errors.Is(err, os.ErrNotExist) {
		return blocked, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		record, readErr := readOptionalObject(filepath.Join(stateDir, "actions", entry.Name()))
		if readErr != nil {
			return nil, readErr
		}
		if blocksDuplicate(record["status"]) {
			blocked[fmt.Sprint(record["dedupe_key"])] = true
		}
	}
	return blocked, nil
}

func blocksDuplicate(status any) bool {
	return status == "succeeded" || status == "indeterminate"
}

func domainTime(value any) string {
	if text, ok := value.(string); ok && text != "" {
		return text
	}
	return time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
}

func errorKind(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "FileNotFoundError"
	}
	return "OSError"
}

func fileName(value string) string {
	if value == "" || value == "unknown" {
		return "unknown"
	}
	var builder strings.Builder
	for _, character := range value {
		if character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || strings.ContainsRune("_.-", character) {
			builder.WriteRune(character)
		} else {
			builder.WriteByte('-')
		}
	}
	return strings.Trim(builder.String(), "-")
}
