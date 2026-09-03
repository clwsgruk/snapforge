package decision

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

// Result contains a planned action, its path, and cache status.
type Result struct {
	Plan   map[string]any
	Path   string
	Reused bool
}

// DecideFile reads a classification and persists its guarded action plan.
func DecideFile(classificationPath, stateDir string, reuseCache bool) (Result, error) {
	store, err := state.New(stateDir)
	if err != nil {
		return Result{}, fmt.Errorf("open state store: %w", err)
	}
	defer func() { _ = store.Close() }() // All writes complete before DecideFile returns.
	runtimeState := map[string]any{}
	_, err = store.LatestDocument(context.Background(), "runtime_state", &runtimeState)
	if err != nil && !errors.Is(err, state.ErrNoDocument) {
		return Result{}, fmt.Errorf("load decision state: %w", err)
	}
	now := domainTime(runtimeState["now"])
	configuration, err := store.Configuration(context.Background())
	if err != nil {
		return Result{}, fmt.Errorf("load automation configuration: %w", err)
	}
	var classification any
	var plan map[string]any
	err = store.ReadDocument(context.Background(), classificationPath, &classification)
	if err != nil {
		kind := errorKind(err)
		plan = map[string]any{"repo": "unknown", "action": "dashboard-only", "dashboard_state": "invalid-classification-json", "dedupe_key": "classification-invalid:malformed-json", "reason": "classification JSON is malformed or unreadable: " + kind, "classification": map[string]any{"class": "invalid", "confidence": "low", "safe_to_automate": false, "recommended_action": "dashboard-only", "evidence": []string{}}}
	} else if invalid := InvalidClassificationPlan(classification); invalid != nil {
		plan = invalid
	} else {
		mapping := classification.(map[string]any)
		fingerprint, err := planFingerprint(mapping, runtimeState, configuration)
		if err != nil {
			return Result{}, err
		}
		if reuseCache {
			cachedPath, cacheErr := store.CachedDocument(context.Background(), "action_plan", fingerprint)
			if cacheErr != nil && !errors.Is(cacheErr, state.ErrNoDocument) {
				return Result{}, cacheErr
			}
			if cachedPath != "" {
				cached := map[string]any{}
				readErr := store.ReadDocument(context.Background(), cachedPath, &cached)
				if readErr != nil {
					return Result{}, readErr
				}
				if reusableAction(cached["action"]) {
					return Result{Plan: cached, Path: cachedPath, Reused: true}, nil
				}
			}
		}
		blocked, historyErr := blockedDedupeKeys(store, runtimeState)
		if historyErr != nil {
			return Result{}, fmt.Errorf("load action history: %w", historyErr)
		}
		plan = BuildActionPlan(mapping, runtimeState, now, func(key string) bool { return blocked[key] })
		applyAutomationConfiguration(plan, configuration)
		ApplyPlanDefaults(plan, classification, classificationPath, now)
		path, writeErr := writePlan(store, plan)
		if writeErr == nil && reuseCache && reusableAction(plan["action"]) {
			writeErr = store.CacheDocument(context.Background(), "action_plan", fingerprint, path)
		}
		return Result{Plan: plan, Path: path}, writeErr
	}
	applyAutomationConfiguration(plan, configuration)
	ApplyPlanDefaults(plan, classification, classificationPath, now)
	path, err := writePlan(store, plan)
	return Result{Plan: plan, Path: path}, err
}

func planFingerprint(classification, runtimeState map[string]any, configuration map[string]json.RawMessage) (string, error) {
	payload, err := json.Marshal([]any{classification, runtimeState, configuration})
	if err != nil {
		return "", fmt.Errorf("encode action-plan fingerprint: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(payload)), nil
}

func applyAutomationConfiguration(plan map[string]any, configuration map[string]json.RawMessage) {
	for storedKey, planKey := range map[string]string{"agent": "agent", "model": "agent_model"} {
		var value string
		if json.Unmarshal(configuration[storedKey], &value) == nil && value != "" {
			plan[planKey] = value
		}
	}
	var guardrails bool
	if json.Unmarshal(configuration["guardrails-enabled"], &guardrails) == nil {
		plan["guardrails_enabled"] = guardrails
	}
}

func reusableAction(value any) bool {
	action := fmt.Sprint(value)
	return action == "dashboard-only" || action == "notify" || action == "remediation-pr-needed"
}

func writePlan(store *state.Store, plan map[string]any) (string, error) {
	repo := strings.TrimPrefix(fmt.Sprint(plan["repo"]), "snapcrafters/")
	action := fmt.Sprint(plan["action"])
	identity := fmt.Sprint(plan["dedupe_key"])
	hash := sha256.Sum256([]byte(identity))
	key := fmt.Sprintf("action-plan-%s-%s-%x", fileName(repo), fileName(action), hash[:8])
	return store.SaveDocument(context.Background(), "action_plan", key, plan)
}

func blockedDedupeKeys(store *state.Store, runtimeState map[string]any) (map[string]bool, error) {
	blocked := map[string]bool{}
	if actions, ok := runtimeState["actions"].([]any); ok {
		for _, value := range actions {
			if action, ok := value.(map[string]any); ok && blocksDuplicate(action["status"]) {
				blocked[fmt.Sprint(action["dedupe_key"])] = true
			}
		}
	}
	entries, err := store.AuditLog(context.Background(), 100000)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if blocksDuplicate(entry.Status) {
			blocked[entry.DedupeKey] = true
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
