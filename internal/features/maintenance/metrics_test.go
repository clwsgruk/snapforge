package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var errActivityAcquisition = errors.New("acquisition unavailable")

type (
	activityAttempt struct {
		phase string
		err   error
	}
	activityRecorder struct {
		mu       sync.Mutex
		attempts []activityAttempt
		active   int
	}
)

func (a *activityRecorder) MaintenanceStarted(string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.active++
}

func (a *activityRecorder) MaintenanceFinished(phase string, _ time.Time, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.active--
	a.attempts = append(a.attempts, activityAttempt{phase: phase, err: err})
}

func (a *activityRecorder) snapshot() ([]activityAttempt, int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return append([]activityAttempt(nil), a.attempts...), a.active
}

type activityGateway struct {
	fakeGateway
	partial        bool
	discoveryCalls atomic.Int32
}

func (g *activityGateway) Get(_ context.Context, path string, target any) error {
	if strings.Contains(path, "/contents/") {
		if g.discoveryCalls.Add(1) == 1 {
			return errActivityAcquisition
		}

		return json.Unmarshal([]byte(`{"content":"org: snapcrafters\nrepos:\n  - name: example\n"}`), target)
	}

	if g.partial {
		return errActivityAcquisition
	}

	return json.Unmarshal([]byte(`{"archived":true}`), target)
}

func TestMaintenanceRepositoryAttemptsAndJournalReplay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partial bool
		record  bool
	}{
		{name: "archived observation", record: true},
		{name: "partial acquisition persists successfully", partial: true, record: true},
		{name: "optional recorder absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newReplayStore(t)
			engine := newTestEngine(t, execution.Config{DatabasePath: store.Path(), ApplicationVersion: RuntimeVersion})
			activity := &activityRecorder{}

			dependencies := Dependencies{Engine: engine, Store: store, Gateway: &activityGateway{partial: tc.partial}}
			if tc.record {
				dependencies.Activity = activity
			}

			service, err := New(Config{NotificationUser: "jnsgruk"}, dependencies)
			if err != nil {
				t.Fatalf("assemble maintenance service: %v", err)
			}

			if err := engine.Launch(); err != nil {
				t.Fatalf("launch execution engine: %v", err)
			}

			handle, err := dbos.RunWorkflow(engine.Context(), service.repositoryWorkflow, RepositoryInput{Repository: "snapcrafters/example"}, dbos.WithWorkflowID("activity-original"))
			if err != nil {
				t.Fatalf("start repository workflow: %v", err)
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil || result.ObservationRef == "" || result.Findings != 0 {
				t.Fatalf("repository result = %+v, error = %v", result, err)
			}

			var observation struct {
				CollectorErrors []any `json:"collector_errors"`
			}
			if err := store.ReadDocument(t.Context(), result.ObservationRef, &observation); err != nil {
				t.Fatalf("read repository observation: %v", err)
			}

			if (len(observation.CollectorErrors) > 0) != tc.partial {
				t.Errorf("collector errors = %v, partial = %v", observation.CollectorErrors, tc.partial)
			}

			attempts, active := activity.snapshot()
			if active != 0 {
				t.Errorf("active = %d, want 0", active)
			}

			want := 0
			if tc.record {
				want = 2
			}

			if len(attempts) != want {
				t.Fatalf("attempts = %v, want %d", attempts, want)
			}

			for index, attempt := range attempts {
				phase := []string{"collection", "publication"}[index]
				if attempt.phase != phase || attempt.err != nil {
					t.Errorf("attempt = %+v, want successful %s", attempt, phase)
				}
			}

			fork, err := dbos.ForkWorkflow[repositoryResult](engine.Context(), dbos.ForkWorkflowInput{OriginalWorkflowID: "activity-original", ForkedWorkflowID: "activity-replayed", StartStep: 2})
			if err != nil {
				t.Fatalf("fork repository journal: %v", err)
			}

			replayed, err := fork.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil || replayed != result {
				t.Fatalf("replay result = %+v, error = %v, want %+v", replayed, err, result)
			}

			after, active := activity.snapshot()
			if len(after) != want || active != 0 {
				t.Errorf("replayed journal added local work: attempts = %v, active = %d", after, active)
			}
		})
	}
}

func TestMaintenanceDiscoveryRetryCountsLocalAttempts(t *testing.T) {
	store := newReplayStore(t)
	engine := newTestEngine(t, execution.Config{DatabasePath: store.Path(), ApplicationVersion: RuntimeVersion})
	activity := &activityRecorder{}

	service, err := New(Config{NotificationUser: "jnsgruk", Collection: collection.Options{TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml"}}, Dependencies{Engine: engine, Store: store, Gateway: &activityGateway{}, Activity: activity})
	if err != nil {
		t.Fatalf("assemble maintenance service: %v", err)
	}

	if err := engine.Launch(); err != nil {
		t.Fatalf("launch execution engine: %v", err)
	}

	handle, err := dbos.RunWorkflow(engine.Context(), service.discoveryWorkflow, time.Unix(100, 0), dbos.WithWorkflowID("activity-discovery"))
	if err != nil {
		t.Fatalf("start discovery workflow: %v", err)
	}

	result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
	if err != nil || result.Enqueued != 1 {
		t.Fatalf("discovery = %+v, error = %v", result, err)
	}

	attempts, _ := activity.snapshot()
	discovery := []activityAttempt{}

	for _, attempt := range attempts {
		if attempt.phase == "discovery" {
			discovery = append(discovery, attempt)
		}
	}

	if len(discovery) != 2 {
		t.Fatalf("discovery attempts = %v, want 2", discovery)
	}

	if discovery[0].err == nil || !strings.Contains(discovery[0].err.Error(), "fetch Tokenator repository inventory") {
		t.Errorf("first attempt error = %v, want acquisition failure", discovery[0].err)
	}

	if discovery[1].err != nil {
		t.Errorf("retry error = %v, want nil", discovery[1].err)
	}
}
