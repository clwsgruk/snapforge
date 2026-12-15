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
	for _, tc := range []struct {
		repo, fixture, classifier, head string
		runID                           int64
	}{
		{"cumulonimbus", "github-release-lookup-403", "github-release-lookup-403", "4a59a9615cd011e31828a447bf11dc28999b656a", 48440250905},
		{"jenkins", "github-release-selection-jenkins", "github-release-selection", "1cd73e49129cb4e4e35a8e0602a0c907d617864c", 48703367953},
		{"opentyrian", "github-release-selection-opentyrian", "github-release-selection", "1408de64185eb94b8aa0091b8f6ed584e49d7dd4", 48702756666},
	} {
		t.Run(tc.repo, func(t *testing.T) {
			var fixture struct {
				Jobs []struct {
					ID, Log     string
					Annotations []string
				}
			}

			data := readReplayFile(t, "../../fixtures/triage/"+tc.fixture+".json")
			if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Jobs) != 1 || len(fixture.Jobs[0].Annotations) != 1 {
				t.Fatalf("load job fixture: %v", err)
			}

			job := fixture.Jobs[0]
			gateway := releaseLookupGateway{repo: "snapcrafters/" + tc.repo, runID: tc.runID, head: tc.head, jobID: job.ID, log: job.Log, annotation: job.Annotations[0]}
			checkRerunReservation(t, gateway, tc.classifier, true)
		})
	}
}

func TestPagesRerunRequiresServiceOutage(t *testing.T) {
	for _, tc := range []struct {
		name, log, classifier string
		rerun                 bool
	}{
		{"state review", "Deployment failed, try again later.", "github-pages-state", false},
		{"ordinary outage", "No server is currently available to service your request", "github-pages-unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := releaseLookupGateway{
				repo: "snapcrafters/example", head: strings.Repeat("a", 40), jobID: "9", runID: 99,
				log: "##[group]Run actions/deploy-pages@v4\n" + tc.log,
			}
			checkRerunReservation(t, gateway, tc.classifier, tc.rerun)
		})
	}
}

func checkRerunReservation(t *testing.T, gateway releaseLookupGateway, classifier string, rerun bool) {
	t.Helper()

	p := directTestPublisher(t, newFakeGit(), nil)

	for i, runID := range []int64{42, 43} {
		now := testPublishTime.Add(-time.Minute + time.Duration(i)*time.Second)
		event, files := observeReleaseLookup(t, runID, now, gateway)

		receipt, err := publishScanFixture(t, &p, event, files)
		if err != nil || !receipt.Accepted || len(receipt.Classifications.Include) != 0 {
			t.Fatalf("monitor %d scan published %+v, %v", runID, receipt, err)
		}

		var effects, alreadyOwned int
		if rerun {
			effects, alreadyOwned = 1-i, i
		}

		plan, err := p.PlanMonitor(t.Context(), runID, 1)
		if err != nil || len(plan.Repairs.Include) != 0 || plan.MissingVerdict != 0 || len(plan.Effects.Include) != effects || plan.AlreadyOwned != alreadyOwned {
			t.Fatalf("monitor %d plan = %+v, %v", runID, plan, err)
		}

		state := readDecisionState(t, &p, plan.CommitSHA)
		for _, item := range plan.Effects.Include {
			index := slices.IndexFunc(state.Dashboard.Operations, func(op databranch.Operation) bool { return op.ID == item.ID })
			if index < 0 {
				t.Fatalf("reserved operation %s missing from dashboard", item.ID)
			}

			action, ok := databranch.AutomaticEffectFor(state.Dashboard, state.Dashboard.Operations[index], false)
			if !ok || item.Route != string(operation.ActionRerun) || action.Effect.Run.ID != gateway.runID || action.Effect.Run.Attempt != 1 ||
				action.Effect.Run.Repository != gateway.repo || action.Effect.HeadSHA != gateway.head {
				t.Fatalf("unexpected rerun binding: %+v", action)
			}
		}

		if len(state.Dashboard.Classifications) == 0 {
			t.Fatalf("monitor %d published no verdict", runID)
		}

		verdict := state.Dashboard.Classifications[len(state.Dashboard.Classifications)-1]
		if verdict.ClassifierID != classifier || verdict.Authoritative != rerun {
			t.Fatalf("monitor %d verdict = %+v", runID, verdict)
		}
	}
}

func observeReleaseLookup(t *testing.T, runID int64, now time.Time, gateway releaseLookupGateway) (operation.Envelope, map[string][]byte) {
	t.Helper()

	repo := gateway.repo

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

type releaseLookupGateway struct {
	repo, head, jobID, log, annotation string
	runID                              int64
}

func (g releaseLookupGateway) JobLog(context.Context, string, string) (string, error) {
	return g.log, nil
}

var errUnexpectedLookupRead = errors.New("unexpected release lookup replay read")

func (g releaseLookupGateway) Get(_ context.Context, request string, out any) error {
	const path = ".github/workflows/sync-version-with-upstream.yml"

	repo := "repos/" + g.repo

	request, _, _ = strings.Cut(request, "?")

	var data string

	switch request {
	case repo:
		data = "{}"
	case repo + "/issues", repo + "/pulls":
		data = "[]"
	case repo + "/check-runs/" + g.jobID + "/annotations":
		data = fmt.Sprintf(`[{"message":%q}]`, g.annotation)
	case repo + "/actions/workflows":
		data = `{"workflows":[{"id":1,"name":"Update","path":"` + path + `","state":"active"}]}`
	case repo + "/actions/runs", repo + "/actions/workflows/1/runs":
		data = fmt.Sprintf(`{"workflow_runs":[{"id":%d,"workflow_id":1,"run_attempt":1,"head_sha":%q,"status":"completed","conclusion":"failure","event":"schedule","name":"Update","path":"`+path+`","created_at":"2023-11-14T00:00:00Z"}]}`, g.runID, g.head)
	case fmt.Sprintf("%s/actions/runs/%d/attempts/1/jobs", repo, g.runID):
		data = fmt.Sprintf(`{"jobs":[{"id":%s,"name":"Sync version with upstream","conclusion":"failure","check_run_url":"https://api.github.com/`+repo+`/check-runs/%s"}]}`, g.jobID, g.jobID)
	default:
		return fmt.Errorf("%w: %s", errUnexpectedLookupRead, request)
	}

	decoder := json.NewDecoder(strings.NewReader(data))
	decoder.UseNumber()

	return decoder.Decode(out)
}
