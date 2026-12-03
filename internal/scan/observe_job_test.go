package scan

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestClientOpenFailurePreservesPinnedInventory(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
	pin := databranch.ScanInventoryPin{
		RunID: 42, Repositories: []string{"snapcrafters/a", "snapcrafters/b"},
		Inventory: inventorySource(DefaultTokenatorRepository, DefaultTokenatorPath, now(), []byte("pinned inventory")),
	}

	job := ObserveJob{
		Run:       operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		Inventory: filepath.Join(t.TempDir(), "inventory.json"), PinOutcome: operation.StepSuccess, OutputDir: t.TempDir(),
	}

	data, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(job.Inventory, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := job.RunJob(t.Context(), func() (Gateway, error) { return nil, io.ErrUnexpectedEOF }, now); err != nil {
		t.Fatal(err)
	}

	data, err = os.ReadFile(filepath.Join(job.OutputDir, "envelope.json"))
	if err != nil {
		t.Fatal(err)
	}

	event, err := operation.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	scan := event.ScanResult
	if event.Outcome != operation.OutcomeScanIncomplete || scan == nil || len(scan.Repositories) != 0 ||
		!slices.Equal(scan.ExpectedRepositories, pin.Repositories) || scan.Inventory.Digest != pin.Inventory.Digest {
		t.Fatalf("incomplete scan lost its inventory: %+v", event)
	}
}

func TestRepositoryReadLimitIsSharedByGetAndJobLog(t *testing.T) {
	for _, logFirst := range []bool{false, true} {
		budget := &scanReadBudget{Gateway: assessedRepositoryGateway{}, remaining: maxScanReads, repositoryRemaining: maxRepositoryReads}

		for i := range 66 {
			var err error
			if (i%2 == 0) == logFirst {
				_, err = budget.JobLog(t.Context(), "snapcrafters/example", "9")
			} else {
				err = budget.Get(t.Context(), "repos/snapcrafters/example", &map[string]any{})
			}

			if i < 64 && err != nil || i >= 64 && !errors.Is(err, errReadBudget) {
				t.Fatalf("read %d (log first=%t): %v", i+1, logFirst, err)
			}
		}
	}
}
