package maintenance

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
)

// newTestEngine registers shutdown before callers register workflows or launch.
// Callers register store cleanup first so LIFO cleanup stops DBOS before closing
// application state, including when fixture construction fails before launch.
func newTestEngine(t *testing.T, config execution.Config) *execution.Engine {
	t.Helper()

	engine, err := execution.New(t.Context(), config)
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
