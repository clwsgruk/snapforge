package repair

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

const routingController = "clwsgruk/snapforge"

var (
	errAmbiguousDispatch = errors.New("lost dispatch response")
	errUnexpectedRoute   = errors.New("unexpected repair dispatch")
)

type routingFixture struct {
	calls     []map[string]string
	runs      []repairRun
	onFirst   error
	listCalls int
}

func (rf *routingFixture) Get(_ context.Context, _ string, result any) error {
	rf.listCalls++
	result.(*struct {
		Runs []repairRun `json:"workflow_runs"`
	}).Runs = rf.runs

	return nil
}

func (rf *routingFixture) DispatchWorkflow(_ context.Context, repository, workflow, ref string, inputs map[string]string) error {
	if repository != routingController || workflow != repairWorkflow || ref != repairRef {
		return fmt.Errorf("%w: %s/%s on %s", errUnexpectedRoute, repository, workflow, ref)
	}

	rf.calls = append(rf.calls, inputs)
	repair := automaticRepair{
		operationID: inputs["operation_id"], finding: observation.Finding{Repository: inputs["repository"], ID: inputs["finding_id"]},
	}

	rf.runs = append(rf.runs, announcedRepair(repair, operation.AutomaticRepairActorID))
	if len(rf.calls) == 1 {
		return rf.onFirst
	}

	return nil
}

func announcedRepair(repair automaticRepair, actor int64) repairRun {
	title := fmt.Sprintf("snapforge:repair:op=%s;repo=%s;finding=%s;parent=-;retry=-;iteration=0;request=-",
		repair.operationID, repair.finding.Repository, repair.finding.ID)
	run := repairRun{Title: title, Event: "workflow_dispatch", Branch: repairRef}
	run.Actor.ID = actor
	run.Actor.Login = operation.AutomaticRepairActor
	run.HeadRepository.Name = routingController

	return run
}

func routingSnapshot(number int) snapshot.Dashboard {
	observed := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	view := snapshot.Dashboard{LastScan: &snapshot.Scan{ID: "scan-current", Status: snapshot.ScanComplete}}

	for index := range number {
		repository := fmt.Sprintf("snapcrafters/repo-%d", index)
		finding := observation.Finding{
			ID: fmt.Sprintf("finding-%d", index), Repository: repository, Kind: "failed-run",
			Status: observation.FindingOpen, LastSeenAt: observed, Summary: "package build failed",
		}

		view.Findings = append(view.Findings, finding)
		view.Coverage = append(view.Coverage, snapshot.RepositoryCoverage{
			Repository: repository, ScanID: view.LastScan.ID, CollectedAt: observed,
		})
		view.Classifications = append(view.Classifications, observation.Classification{
			ID: fmt.Sprintf("classification-%d", index), Repository: repository, FindingID: finding.ID,
			Authoritative: true, Disposition: observation.NonTransient, CreatedAt: observed, Summary: "repair required",
		})
		view.Operations = append(view.Operations, snapshot.Operation{
			ID: operation.AutomaticRepairID(repository, finding.ID), Kind: operation.KindRepair, Status: operation.StatusPending,
			Subject:   operation.Subject{Repository: repository, FindingID: finding.ID},
			CreatedAt: observed.Add(time.Duration(index) * time.Second),
			Budget:    &snapshot.RepairBudget{MaxIterations: operation.MaxRepairIterations},
		})
	}

	return view
}

func TestAutomaticRepairRoutesOnlyCurrentReservations(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		view := routingSnapshot(1)

		switch hegel.Draw(ht, hegel.Integers(0, 5)) {
		case 1:
			view.LastScan.MissingRepositories = []string{view.Findings[0].Repository}
		case 2:
			view.Operations[0].RequestID = "req-operator"
		case 3:
			newer := view.Classifications[0]
			newer.ID, newer.Revision, newer.Authoritative = "classification-newer", 1, false
			view.Classifications = append(view.Classifications, newer)
		case 4:
			view.Coverage[0].ScanID = "scan-old"
		case 5:
			view.Findings[0].Status = observation.FindingResolved
		default:
			fake := &routingFixture{}

			count, err := RouteAutomaticRepairs(t.Context(), fake, routingController, view)
			if count != 1 || err != nil {
				ht.Fatalf("route = (%d, %v), want one matching dispatch", count, err)
			}

			return
		}

		fake := &routingFixture{}

		_, _ = RouteAutomaticRepairs(t.Context(), fake, routingController, view)
		if len(fake.calls) != 0 || fake.listCalls != 0 {
			ht.Fatal("ineligible source reached the GitHub dispatcher")
		}
	})
}

func TestAutomaticRepairResumesAfterLostResponseWithoutDuplicate(t *testing.T) {
	t.Parallel()

	view := routingSnapshot(8)
	candidates := eligibleAutomaticRepairs(view)
	fake := &routingFixture{
		onFirst: errAmbiguousDispatch,
		runs:    []repairRun{announcedRepair(candidates[0], 42), announcedRepair(candidates[1], operation.AutomaticRepairActorID)},
	}

	if _, err := RouteAutomaticRepairs(t.Context(), fake, routingController, view); !errors.Is(err, errAmbiguousDispatch) {
		t.Fatalf("route after lost response: %v", err)
	}

	count, err := RouteAutomaticRepairs(t.Context(), fake, routingController, view)
	if err != nil || count != repairDispatchLimit {
		t.Fatalf("resume route = (%d, %v), want %d dispatches", count, err, repairDispatchLimit)
	}

	if len(fake.calls) != repairDispatchLimit+1 || fake.calls[1]["operation_id"] != candidates[2].operationID ||
		slices.ContainsFunc(fake.calls[1:], func(call map[string]string) bool { return call["operation_id"] == candidates[0].operationID }) {
		t.Fatalf("resume dispatched an existing run or skipped pending order: %+v", fake.calls)
	}

	for _, inputs := range fake.calls {
		if len(inputs) != 5 || inputs["finding_summary"] == "" || inputs["classification_summary"] == "" {
			t.Fatalf("unexpected automatic dispatch inputs: %+v", inputs)
		}
	}
}
