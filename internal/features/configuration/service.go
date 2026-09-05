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

	"github.com/clwsgruk/snapcrafters-monitor/internal/agent"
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
	Revision int64     `json:"revision"`
	Settings []Setting `json:"settings"`
}

// Update requests a batch of override changes. JSON null clears an override.
type Update struct {
	Revision            int64                      `json:"revision"`
	Changes             map[string]json.RawMessage `json:"changes"`
	ConfirmWriteActions bool                       `json:"confirm_write_actions"`
}

// Service owns the in-process effective configuration.
type Service struct {
	mu        sync.RWMutex
	store     Store
	baseline  map[string]any
	overrides map[string]json.RawMessage
	revision  int64
	apply     Applier
}

// New loads explicit overrides over the supplied deployment baseline.
func New(ctx context.Context, store Store, baseline map[string]any) (*Service, error) {
	revision, overrides, err := store.ConfigurationOverrides(ctx)
	if err != nil {
		return nil, err
	}
	s := &Service{store: store, baseline: cloneValues(baseline), overrides: overrides, revision: revision}
	if _, err := s.effectiveLocked(); err != nil {
		return nil, fmt.Errorf("load configuration overrides: %w", err)
	}
	return s, nil
}

// SetApplier installs the runtime policy callback after dependent services exist.
func (s *Service) SetApplier(apply Applier) { s.mu.Lock(); defer s.mu.Unlock(); s.apply = apply }

// Effective returns a copy of the currently resolved values.
func (s *Service) Effective() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	values, _ := s.effectiveLocked()
	return values
}

// Snapshot returns display metadata, deployment baselines, and explicit overrides.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	effective, _ := s.effectiveLocked()
	keys := make([]string, 0, len(s.baseline))
	for key := range s.baseline {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	settings := make([]Setting, 0, len(keys))
	for _, key := range keys {
		definition := describe(key)
		setting := Setting{
			Key: key, Section: definition.section, Label: label(key), Description: definition.description,
			Type: definition.valueType, Baseline: s.baseline[key], Effective: effective[key], Editable: definition.editable,
		}
		if raw, ok := s.overrides[key]; ok {
			_ = json.Unmarshal(raw, &setting.Override)
		}
		settings = append(settings, setting)
	}
	return Snapshot{Revision: s.revision, Settings: settings}
}

// Update applies a complete batch only when the caller's revision is current.
func (s *Service) Update(ctx context.Context, update Update) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if update.Revision != s.revision {
		return Snapshot{}, ErrConflict
	}
	changes := make(map[string]json.RawMessage, len(update.Changes))
	candidate := cloneRaw(s.overrides)
	for key, raw := range update.Changes {
		definition := describe(key)
		if _, exists := s.baseline[key]; !exists || !definition.editable {
			return Snapshot{}, fmt.Errorf("%s cannot be changed from the dashboard", key)
		}
		if string(raw) == "null" {
			delete(candidate, key)
			changes[key] = json.RawMessage("null")
			continue
		}
		if err := validateValue(key, definition.valueType, raw); err != nil {
			return Snapshot{}, err
		}
		candidate[key] = append(json.RawMessage(nil), raw...)
		changes[key] = append(json.RawMessage(nil), raw...)
	}
	if enablesWrites(s.baseline, s.overrides, candidate) && !update.ConfirmWriteActions {
		return Snapshot{}, errors.New("enabling write actions requires explicit confirmation")
	}
	oldOverrides := s.overrides
	oldEffective, _ := s.effectiveLocked()
	newEffective, err := effective(s.baseline, candidate)
	if err != nil {
		return Snapshot{}, err
	}
	newRevision, err := s.store.UpdateConfigurationOverrides(ctx, s.revision, changes)
	if err != nil {
		return Snapshot{}, err
	}
	if s.apply != nil {
		if err := s.apply(ctx, newEffective); err != nil {
			reversal := reversalChanges(oldOverrides, candidate)
			rolledBackRevision, rollbackErr := s.store.UpdateConfigurationOverrides(ctx, newRevision, reversal)
			if rollbackErr == nil {
				s.revision = rolledBackRevision
				s.overrides = oldOverrides
				_ = s.apply(ctx, oldEffective)
			}
			return Snapshot{}, errors.Join(fmt.Errorf("apply configuration: %w", err), rollbackErr)
		}
	}
	s.revision = newRevision
	s.overrides = candidate
	return s.snapshotLocked(newEffective), nil
}

// ErrConflict reports an update based on a stale settings page.
var ErrConflict = errors.New("configuration revision conflict")

func (s *Service) effectiveLocked() (map[string]any, error) {
	return effective(s.baseline, s.overrides)
}

func (s *Service) snapshotLocked(effectiveValues map[string]any) Snapshot {
	keys := make([]string, 0, len(s.baseline))
	for key := range s.baseline {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	settings := make([]Setting, 0, len(keys))
	for _, key := range keys {
		definition := describe(key)
		item := Setting{Key: key, Section: definition.section, Label: label(key), Description: definition.description, Type: definition.valueType, Baseline: s.baseline[key], Effective: effectiveValues[key], Editable: definition.editable}
		if raw, ok := s.overrides[key]; ok {
			_ = json.Unmarshal(raw, &item.Override)
		}
		settings = append(settings, item)
	}
	return Snapshot{Revision: s.revision, Settings: settings}
}

func effective(baseline map[string]any, overrides map[string]json.RawMessage) (map[string]any, error) {
	result := cloneValues(baseline)
	for key, raw := range overrides {
		if _, exists := baseline[key]; !exists {
			continue
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, fmt.Errorf("decode %s override: %w", key, err)
		}
		result[key] = value
	}
	return result, nil
}

func cloneValues(values map[string]any) map[string]any {
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = value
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

func enablesWrites(baseline map[string]any, old, candidate map[string]json.RawMessage) bool {
	before, _ := effective(baseline, old)
	after, _ := effective(baseline, candidate)
	oldValue, _ := before["write-actions"].(bool)
	newValue, _ := after["write-actions"].(bool)
	return !oldValue && newValue
}

func validateValue(key, valueType string, raw json.RawMessage) error {
	switch valueType {
	case "boolean":
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("%s must be enabled or disabled", key)
		}
	case "integer", "duration":
		var value int64
		if err := json.Unmarshal(raw, &value); err != nil || value <= 0 {
			return fmt.Errorf("%s must be a positive whole number", key)
		}
	default:
		var value string
		if err := json.Unmarshal(raw, &value); err != nil || strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s must not be empty", key)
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
