package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
)

// Exercise the wire boundary between scan and publisher. A second monitor sees
// the same failed attempt and must reuse the first monitor's reservation.
func TestReleaseLookupReplayReservesOneFailedJobsRerun(t *testing.T) {
	var fixture struct {
		Jobs []struct{ Log string }
	}

	if err := json.Unmarshal(readReplayFile(t, "../../fixtures/triage/github-release-lookup-403.json"), &fixture); err != nil || len(fixture.Jobs) != 1 {
		t.Fatalf("load Cumulonimbus job fixture: %d jobs, %v", len(fixture.Jobs), err)
	}

	p := directTestPublisher(t, newFakeGit(), nil)

	for i, runID := range []int64{42, 43} {
		now := testPublishTime.Add(-time.Minute + time.Duration(i)*time.Second)
		event, files := observeReleaseLookup(t, runID, now, releaseLookupGateway(fixture.Jobs[0].Log))

		receipt, err := publishScanFixture(t, &p, event, files)
		if err != nil || !receipt.Accepted || len(receipt.Classifications.Include) != 0 {
			t.Fatalf("monitor %d scan published %+v, %v", runID, receipt, err)
		}

		plan, err := p.PlanMonitor(t.Context(), runID, 1)
		if err != nil || len(plan.Repairs.Include) != 0 || plan.MissingVerdict != 0 || len(plan.Effects.Include) != 1-i || plan.AlreadyOwned != i {
			t.Fatalf("monitor %d plan = %+v, %v", runID, plan, err)
		}

		state := readDecisionState(t, &p, plan.CommitSHA)
		for _, item := range plan.Effects.Include {
			index := slices.IndexFunc(state.Dashboard.Operations, func(op databranch.Operation) bool { return op.ID == item.ID })
			if index < 0 {
				t.Fatalf("reserved operation %s missing from dashboard", item.ID)
			}

			action, ok := databranch.AutomaticEffectFor(state.Dashboard, state.Dashboard.Operations[index], false)
			if !ok || item.Route != string(operation.ActionRerun) || action.Effect.Run.ID != 48440250905 || action.Effect.Run.Attempt != 1 ||
				action.Effect.Run.Repository != "snapcrafters/cumulonimbus" || action.Effect.HeadSHA != "4a59a9615cd011e31828a447bf11dc28999b656a" {
				t.Fatalf("unexpected rerun binding: %+v", action)
			}
		}

		if len(state.Dashboard.Classifications) == 0 {
			t.Fatalf("monitor %d published no verdict", runID)
		}

		verdict := state.Dashboard.Classifications[len(state.Dashboard.Classifications)-1]
		if verdict.ClassifierID != "github-release-lookup-403" || !verdict.Authoritative {
			t.Fatalf("monitor %d verdict = %+v", runID, verdict)
		}
	}
}

func observeReleaseLookup(t *testing.T, runID int64, now time.Time, gateway scan.Gateway) (operation.Envelope, map[string][]byte) {
	t.Helper()

	const repo = "snapcrafters/cumulonimbus"

	dir := t.TempDir()
	pin := databranch.ScanInventoryPin{
		RunID: runID, Repositories: []string{repo},
		Inventory: operation.ScanInventory{Source: "https://github.com/snapcrafters", FetchedAt: now, Digest: operation.PayloadDigest([]byte(repo))},
	}

	data, err := pin.Encode()
	if err != nil {
		t.Fatal(err)
	}

	job := scan.ObserveJob{
		Run:       operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: runID, Attempt: 1},
		Inventory: filepath.Join(dir, "inventory.json"), PinOutcome: operation.StepSuccess, OutputDir: dir,
	}

	if err := os.WriteFile(job.Inventory, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := job.RunJob(t.Context(), func() (scan.Gateway, error) { return gateway, nil }, func() time.Time { return now }); err != nil {
		t.Fatal(err)
	}

	event, err := operation.Decode(readReplayFile(t, filepath.Join(dir, "envelope.json")))
	if err != nil || event.Outcome != operation.OutcomeCompleted || !event.ScanResult.CoverageComplete() {
		t.Fatalf("collect release lookup: %+v, %v", event.ScanResult, err)
	}

	ref := event.ScanResult.Repositories[0]

	return event, map[string][]byte{ref.Path(): readReplayFile(t, filepath.Join(dir, ref.Path()))}
}

func readReplayFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

type releaseLookupGateway string

func (g releaseLookupGateway) JobLog(context.Context, string, string) (string, error) {
	return string(g), nil
}

var errUnexpectedLookupRead = errors.New("unexpected release lookup replay read")

func (releaseLookupGateway) Get(_ context.Context, request string, out any) error {
	const (
		repo = "repos/snapcrafters/cumulonimbus"
		path = ".github/workflows/sync-version-with-upstream.yml"
	)

	request, _, _ = strings.Cut(request, "?")

	var data string

	switch request {
	case repo:
		data = "{}"
	case repo + "/issues", repo + "/pulls":
		data = "[]"
	case repo + "/check-runs/148789738993/annotations":
		data = `[{"message":"Process completed with exit code 4."}]`
	case repo + "/actions/workflows":
		data = `{"workflows":[{"id":1,"name":"Update","path":"` + path + `","state":"active"}]}`
	case repo + "/actions/runs", repo + "/actions/workflows/1/runs":
		data = `{"workflow_runs":[{"id":48440250905,"workflow_id":1,"run_attempt":1,"head_sha":"4a59a9615cd011e31828a447bf11dc28999b656a","status":"completed","conclusion":"failure","event":"schedule","name":"Update","path":"` + path + `","created_at":"2023-11-14T00:00:00Z"}]}`
	case repo + "/actions/runs/48440250905/attempts/1/jobs":
		data = `{"jobs":[{"id":148789738993,"name":"Sync version with upstream","conclusion":"failure","check_run_url":"https://api.github.com/` + repo + `/check-runs/148789738993"}]}`
	default:
		return fmt.Errorf("%w: %s", errUnexpectedLookupRead, request)
	}

	decoder := json.NewDecoder(strings.NewReader(data))
	decoder.UseNumber()

	return decoder.Decode(out)
}
