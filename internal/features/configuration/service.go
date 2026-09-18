// Package configuration manages deployment baselines and operator overrides.
package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/clwsgruk/snapforge/internal/agent"
)

var (
	errRecoveryRequired          = errors.New("configuration recovery requires operator reconciliation")
	errImmutableSetting          = errors.New("setting cannot be changed from the dashboard")
	errWriteConfirmationRequired = errors.New("enabling write actions requires explicit confirmation")
	errInvalidBooleanSetting     = errors.New("setting must be enabled or disabled")
	errInvalidIntegerSetting     = errors.New("setting must be a positive whole number")
	errEmptySetting              = errors.New("setting must not be empty")
)

// Store persists revisioned configuration overrides.
type Store interface {
	ConfigurationOverrides(context.Context) (int64, map[string]json.RawMessage, error)
	UpdateConfigurationOverrides(context.Context, int64, map[string]json.RawMessage) (int64, error)
}

// Applier updates runtime policy after an override is persisted.
type Applier func(context.Context, map[string]any) error

// Setting is one configuration value rendered by the dashboard.
type Setting struct {
	Key         string `json:"key"`
	Section     string `json:"section"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Baseline    any    `json:"baseline"`
	Override    any    `json:"override,omitempty"`
	Effective   any    `json:"effective"`
	Editable    bool   `json:"editable"`
}

// Snapshot is the complete configuration view at a stable revision.
type Snapshot struct {
	Revision      int64     `json:"revision"`
	Settings      []Setting `json:"settings"`
	RecoveryError string    `json:"recovery_error,omitempty"`
}

// Update requests a batch of override changes. JSON null clears an override.
type Update struct {
	Revision            int64                      `json:"revision"`
	Changes             map[string]json.RawMessage `json:"changes"`
	ConfirmWriteActions bool                       `json:"confirm_write_actions"`
}

// Service owns the in-process effective configuration.
type Service struct {
	mu                sync.RWMutex
	store             Store
	baseline          map[string]any
	overrides         map[string]json.RawMessage
	revision          int64
	apply             Applier
	resolved          map[string]any
	recoveryError     string
	onRecoveryFailure func()
}

// New loads explicit overrides over the supplied deployment baseline.
func New(ctx context.Context, store Store, baseline map[string]any) (*Service, error) {
	revision, overrides, err := store.ConfigurationOverrides(ctx)
	if err != nil {
		return nil, err
	}

	s := &Service{
		store:     store,
		baseline:  cloneValues(baseline),
		overrides: cloneRaw(overrides),
		revision:  revision,
	}

	s.resolved, err = effective(s.baseline, s.overrides)
	if err != nil {
		return nil, fmt.Errorf("load configuration overrides: %w", err)
	}

	return s, nil
}

// SetApplier installs the runtime policy callback after dependent services exist.
func (s *Service) SetApplier(apply Applier) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.apply = apply
}

// SetRecoveryFailureHandler installs the process fail-closed action used if
// persistent and runtime configuration cannot both be restored after a failure.
// The callback must not call back into Service or block on network operations.
func (s *Service) SetRecoveryFailureHandler(handler func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.onRecoveryFailure = handler
}

// Effective returns a copy of the currently resolved values.
func (s *Service) Effective() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneValues(s.resolved)
}

// Snapshot returns display metadata, deployment baselines, and explicit overrides.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.snapshotLocked(s.resolved)
}

// Update applies a complete batch only when the caller's revision is current.
func (s *Service) Update(ctx context.Context, update Update) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.recoveryError != "" {
		return Snapshot{}, fmt.Errorf("%w: %s", errRecoveryRequired, s.recoveryError)
	}

	if update.Revision != s.revision {
		return Snapshot{}, ErrConflict
	}

	changes := make(map[string]json.RawMessage, len(update.Changes))
	candidate := cloneRaw(s.overrides)

	for key, raw := range update.Changes {
		definition := describe(key)
		if _, exists := s.baseline[key]; !exists || !definition.editable {
			return Snapshot{}, fmt.Errorf("%w: %s", errImmutableSetting, key)
		}

		if string(raw) == "null" {
			delete(candidate, key)
			changes[key] = json.RawMessage("null")

			continue
		}

		validationErr := validateValue(key, definition.valueType, raw)
		if validationErr != nil {
			return Snapshot{}, validationErr
		}

		candidate[key] = append(json.RawMessage(nil), raw...)
		changes[key] = append(json.RawMessage(nil), raw...)
	}

	oldOverrides := s.overrides
	oldEffective := s.resolved

	newEffective, err := effective(s.baseline, candidate)
	if err != nil {
		return Snapshot{}, err
	}

	oldWrites, _ := oldEffective["write-actions"].(bool)

	newWrites, _ := newEffective["write-actions"].(bool)
	if !oldWrites && newWrites && !update.ConfirmWriteActions {
		return Snapshot{}, errWriteConfirmationRequired
	}

	newRevision, err := s.store.UpdateConfigurationOverrides(ctx, s.revision, changes)
	if err != nil {
		return Snapshot{}, err
	}

	if s.apply != nil {
		applyErr := s.apply(ctx, cloneValues(newEffective))
		if applyErr != nil {
			return Snapshot{}, s.restore(ctx, oldOverrides, candidate, oldEffective, newRevision, applyErr)
		}
	}

	s.revision = newRevision
	s.overrides = candidate
	s.resolved = newEffective

	return s.snapshotLocked(newEffective), nil
}

// ErrConflict reports an update based on a stale settings page.
var ErrConflict = errors.New("configuration revision conflict")

func (s *Service) snapshotLocked(effectiveValues map[string]any) Snapshot {
	keys := make([]string, 0, len(s.baseline))
	for key := range s.baseline {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	settings := make([]Setting, 0, len(keys))
	for _, key := range keys {
		definition := describe(key)

		item := Setting{
			Key:         key,
			Section:     definition.section,
			Label:       label(key),
			Description: definition.description,
			Type:        definition.valueType,
			Baseline:    cloneValue(s.baseline[key]),
			Effective:   cloneValue(effectiveValues[key]),
			Editable:    definition.editable,
		}
		if _, ok := s.overrides[key]; ok {
			item.Override = cloneValue(effectiveValues[key])
		}

		settings = append(settings, item)
	}

	return Snapshot{
		Revision:      s.revision,
		Settings:      settings,
		RecoveryError: s.recoveryError,
	}
}

func effective(baseline map[string]any, overrides map[string]json.RawMessage) (map[string]any, error) {
	result := cloneValues(baseline)
	for key, raw := range overrides {
		if _, exists := baseline[key]; !exists {
			continue
		}

		var value any

		decodeErr := json.Unmarshal(raw, &value)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode %s override: %w", key, decodeErr)
		}

		result[key] = cloneValue(value)
	}

	return result, nil
}

func cloneValue(value any) any {
	switch value := value.(type) {
	case []string:
		return append([]string(nil), value...)
	case []any:
		result := make([]any, len(value))
		for index, item := range value {
			result[index] = cloneValue(item)
		}

		return result
	case map[string]any:
		return cloneValues(value)
	case json.RawMessage:
		return append(json.RawMessage(nil), value...)
	default:
		return value
	}
}

func cloneValues(values map[string]any) map[string]any {
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = cloneValue(value)
	}

	return result
}

func cloneRaw(values map[string]json.RawMessage) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		result[key] = append(json.RawMessage(nil), value...)
	}

	return result
}

func reversalChanges(old, current map[string]json.RawMessage) map[string]json.RawMessage {
	result := map[string]json.RawMessage{}

	for key := range current {
		if _, ok := old[key]; !ok {
			result[key] = json.RawMessage("null")
		}
	}

	for key, value := range old {
		result[key] = append(json.RawMessage(nil), value...)
	}

	return result
}

func validateValue(key, valueType string, raw json.RawMessage) error {
	switch valueType {
	case "boolean":
		var value bool

		decodeErr := json.Unmarshal(raw, &value)
		if decodeErr != nil {
			return fmt.Errorf("%w: %s", errInvalidBooleanSetting, key)
		}
	case "integer", "duration":
		var value int64

		integerErr := json.Unmarshal(raw, &value)
		if integerErr != nil || value <= 0 {
			return fmt.Errorf("%w: %s", errInvalidIntegerSetting, key)
		}
	default:
		var value string

		stringErr := json.Unmarshal(raw, &value)
		if stringErr != nil || strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: %s", errEmptySetting, key)
		}

		if parts := profileSetting.FindStringSubmatch(key); parts != nil {
			var err error

			switch parts[1] {
			case "model":
				err = agent.ValidateModel(value)
			case "cpus":
				err = agent.ValidateCPUs(value)
			case "memory":
				err = agent.ValidateMemory(value)
			}

			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	}

	return nil
}
