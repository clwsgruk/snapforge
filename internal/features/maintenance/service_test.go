package maintenance

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

type fakeGateway struct{}

func (fakeGateway) Get(context.Context, string, any) error        { return nil }
func (fakeGateway) Do(context.Context, string, string, any) error { return nil }
func (fakeGateway) JobLog(context.Context, string, string) (string, error) {
	return "", nil
}

func TestServiceRegistersDBOSOnApplicationDatabase(t *testing.T) {
	root := t.TempDir()

	store, err := state.New(root)
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("store.Close() failed: %v", closeErr)
		}
	})

	engine, err := execution.New(t.Context(), execution.Config{DatabasePath: filepath.Join(root, "monitor.db"), ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("execution.New() failed: %v", err)
	}

	service, err := New(Config{
		Collection: collection.Options{}, Schedule: "0 0 * * * *", NotificationUser: "jnsgruk",
	}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.Default()})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	if service == nil {
		t.Fatal("New() service = nil")
	}

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("engine.Launch() failed: %v", launchErr)
	}

	applyScheduleErr := service.ApplySchedule()
	if applyScheduleErr != nil {
		t.Fatalf("ApplySchedule() failed: %v", applyScheduleErr)
	}

	workflowID, err := EnqueueDiscovery(t.Context(), filepath.Join(root, "monitor.db"), "client-test")
	if err != nil {
		t.Fatalf("EnqueueDiscovery() failed: %v", err)
	}

	if workflowID != "discovery:client-test" {
		t.Fatalf("EnqueueDiscovery() ID = %q, want discovery:client-test", workflowID)
	}

	handle, err := dbos.RetrieveWorkflow[discoveryResult](engine.Context(), workflowID)
	if err != nil {
		t.Fatalf("RetrieveWorkflow() failed: %v", err)
	}

	status, err := handle.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus() failed: %v", err)
	}

	if status.Status == dbos.WorkflowStatusCancelled {
		t.Fatal("client-only enqueue cancelled the service-owned workflow")
	}

	schedules, err := dbos.ListSchedules(engine.Context())
	if err != nil || len(schedules) != 1 || schedules[0].ScheduleName != discoverySchedule || schedules[0].Status != dbos.ScheduleStatusActive {
		t.Fatalf("ListSchedules() = %#v, %v, want active discovery schedule", schedules, err)
	}

	pauseScheduleErr := service.PauseSchedule()
	if pauseScheduleErr != nil {
		t.Fatalf("PauseSchedule() failed: %v", pauseScheduleErr)
	}

	schedule, err := dbos.GetSchedule(engine.Context(), discoverySchedule)
	if err != nil || schedule.Status != dbos.ScheduleStatusPaused {
		t.Fatalf("GetSchedule() = %#v, %v, want paused", schedule, err)
	}

	shutdownErr := engine.Shutdown(5 * time.Second)
	if shutdownErr != nil {
		t.Fatalf("engine.Shutdown() failed: %v", shutdownErr)
	}
}
