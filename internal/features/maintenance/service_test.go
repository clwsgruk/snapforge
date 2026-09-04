package maintenance

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/collection"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

type fakeGateway struct{}

func (fakeGateway) Get(context.Context, string, any) error        { return nil }
func (fakeGateway) Do(context.Context, string, string, any) error { return nil }
func (fakeGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func TestServiceRegistersDBOSOnApplicationDatabase(t *testing.T) {
	root := t.TempDir()
	store, err := state.New(root)
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("store.Close() failed: %v", err)
		}
	})
	engine, err := execution.New(t.Context(), execution.Config{DatabasePath: filepath.Join(root, "monitor.db"), ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("execution.New() failed: %v", err)
	}
	service, err := New(Config{
		Collection: collection.Options{StateDir: root}, Schedule: "0 0 * * * *", NotificationUser: "jnsgruk",
	}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.Default()})
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	if service == nil {
		t.Fatal("New() service = nil")
	}
	if err := engine.Launch(); err != nil {
		t.Fatalf("engine.Launch() failed: %v", err)
	}
	if err := service.ApplySchedule(); err != nil {
		t.Fatalf("ApplySchedule() failed: %v", err)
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
	if err := service.PauseSchedule(); err != nil {
		t.Fatalf("PauseSchedule() failed: %v", err)
	}
	schedule, err := dbos.GetSchedule(engine.Context(), discoverySchedule)
	if err != nil || schedule.Status != dbos.ScheduleStatusPaused {
		t.Fatalf("GetSchedule() = %#v, %v, want paused", schedule, err)
	}
	if err := engine.Shutdown(5 * time.Second); err != nil {
		t.Fatalf("engine.Shutdown() failed: %v", err)
	}
}
