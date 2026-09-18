package execution

import (
	"testing"
	"time"
)

// Register and launch stay in each Test so workflow definitions remain visible.
func newExecutionTestEngine(t *testing.T, config Config) *Engine {
	t.Helper()

	engine, err := New(t.Context(), config)
	if err != nil {
		t.Fatalf("create execution engine: %v", err)
	}

	t.Cleanup(func() {
		if err := engine.Shutdown(5 * time.Second); err != nil {
			t.Errorf("shutdown execution engine: %v", err)
		}
	})

	return engine
}
