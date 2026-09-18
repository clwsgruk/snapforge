package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const recoveryTimeout = 5 * time.Second

func (s *Service) restore(ctx context.Context, old, candidate map[string]json.RawMessage, oldEffective map[string]any, revision int64, applyErr error) error {
	// Disconnecting the browser cannot interrupt compensation of a committed update.
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryTimeout)
	defer cancel()

	restoredRevision, persistenceErr := s.store.UpdateConfigurationOverrides(recoveryCtx, revision, reversalChanges(old, candidate))

	runtimeErr := s.apply(recoveryCtx, cloneValues(oldEffective))
	if persistenceErr == nil && runtimeErr == nil {
		s.revision, s.overrides, s.resolved = restoredRevision, old, oldEffective

		return fmt.Errorf("apply configuration: %w", applyErr)
	}

	problem := errors.Join(fmt.Errorf("apply configuration: %w", applyErr), contextualError("restore persisted configuration", persistenceErr), contextualError("restore runtime configuration", runtimeErr))

	if s.onRecoveryFailure != nil {
		s.onRecoveryFailure()
	}
	// Persist the safety posture independently of the original request and failed
	// rollback, so a normal restart cannot silently reenable writes.
	safetyCtx, safetyCancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryTimeout)
	defer safetyCancel()

	actualRevision, actual, err := s.store.ConfigurationOverrides(safetyCtx)
	if err == nil {
		actual = cloneRaw(actual)

		actualRevision, err = s.store.UpdateConfigurationOverrides(safetyCtx, actualRevision, map[string]json.RawMessage{"write-actions": json.RawMessage("false")})
		if err == nil {
			actual["write-actions"] = json.RawMessage("false")
			s.revision, s.overrides = actualRevision, actual
		}
	}

	problem = errors.Join(problem, contextualError("persist disabled write actions; verify storage before restart", err))
	// Other values may be indeterminate. The diagnostic makes this explicit and
	// prevents more updates until an operator reconciles the process and storage.
	s.resolved = cloneValues(oldEffective)
	s.resolved["write-actions"] = false
	s.recoveryError = problem.Error()

	return problem
}

func contextualError(operation string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s: %w", operation, err)
}
