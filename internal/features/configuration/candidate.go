package configuration

import (
	"encoding/json"
	"fmt"
)

// preparedUpdate owns the validated overrides, persistence changes and effective values.
type preparedUpdate struct {
	overrides map[string]json.RawMessage
	changes   map[string]json.RawMessage
	effective map[string]any
}

// prepareUpdate validates a candidate without publishing it. The caller holds s.mu.
func (s *Service) prepareUpdate(update Update) (preparedUpdate, error) {
	changes := make(map[string]json.RawMessage, len(update.Changes))
	candidate := cloneRaw(s.overrides)

	for key, raw := range update.Changes {
		definition := describe(key)
		if _, exists := s.baseline[key]; !exists || !definition.editable {
			return preparedUpdate{}, fmt.Errorf("%w: %s", errImmutableSetting, key)
		}

		if string(raw) == "null" {
			delete(candidate, key)
			changes[key] = json.RawMessage("null")

			continue
		}

		validationErr := validateValue(key, definition.valueType, raw)
		if validationErr != nil {
			return preparedUpdate{}, validationErr
		}

		candidate[key] = append(json.RawMessage(nil), raw...)
		changes[key] = append(json.RawMessage(nil), raw...)
	}

	newEffective, err := effective(s.baseline, candidate)
	if err != nil {
		return preparedUpdate{}, err
	}

	oldWrites, _ := s.resolved["write-actions"].(bool)

	newWrites, _ := newEffective["write-actions"].(bool)
	if !oldWrites && newWrites && !update.ConfirmWriteActions {
		return preparedUpdate{}, errWriteConfirmationRequired
	}

	return preparedUpdate{
		overrides: candidate,
		changes:   changes,
		effective: newEffective,
	}, nil
}
