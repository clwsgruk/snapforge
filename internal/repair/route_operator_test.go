package repair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type operatorRoutingFixture struct {
	pages    []operatorRunPage
	requests []int
	posts    []map[string]string
	dispatch error
}

type operatorRunPage struct {
	Total *int        `json:"total_count"`
	Runs  []repairRun `json:"workflow_runs"`
}

func (f *operatorRoutingFixture) Get(_ context.Context, path string, result any) error {
	parsed, err := url.Parse(path)
	if err != nil {
		return err
	}

	query := parsed.Query()
	if parsed.Path != "repos/"+routingController+"/actions/workflows/repair.yml/runs" ||
		query.Get("branch") != repairRef || query.Get("event") != "workflow_dispatch" ||
		query.Get("per_page") != "100" || !strings.HasPrefix(query.Get("created"), ">=") {
		return fmt.Errorf("%w: unexpected route query", errUnexpectedRoute)
	}

	page, err := strconv.Atoi(query.Get("page"))
	if err != nil || page < 1 || page > len(f.pages) {
		return fmt.Errorf("%w: unexpected route page", errUnexpectedRoute)
	}

	f.requests = append(f.requests, page)

	encoded, err := json.Marshal(f.pages[page-1])
	if err != nil {
		return err
	}

	return json.Unmarshal(encoded, result)
}

func (f *operatorRoutingFixture) DispatchWorkflow(_ context.Context, repository, workflow, ref string, inputs map[string]string) error {
	if repository != routingController || workflow != repairWorkflow || ref != repairRef {
		return errUnexpectedRoute
	}

	f.posts = append(f.posts, inputs)

	return f.dispatch
}

func operatorRepairFixture(action operation.Action) (snapshot.Dashboard, OperatorRoute) {
	view := routingSnapshot(1)
	request := "req-operator"

	id, err := operation.RepairIDForRequest(action, request)
	if err != nil {
		panic(err)
	}

	child := &view.Operations[0]
	child.ID, child.RequestID = id, request

	decision := snapshot.Operation{
		ID: "op-decision-req-operator", Kind: operation.KindDecision, Status: operation.StatusSucceeded,
		Subject: child.Subject, RequestID: request,
	}

	route := OperatorRoute{OperationID: id}
	if action == operation.ActionRevise {
		route.UsedIterations, route.Guidance = 2, "Preserve the known base."
		child.Lineage.ParentOperationID = "op-previous"
		decision.Outcome, decision.Subject.ActionID, decision.Subject.ProposalID = operation.OutcomeRevisionRequested, "action-one", "proposal-one"
		intent := operation.NewIntent(action, decision.Subject.ActionID, "binding-one", route.Guidance)
		decision.Intent = &intent
	} else {
		child.Lineage.RetryOf = "op-previous"
		decision.Outcome = operation.OutcomeRetryRequested
		intent := operation.NewIntent(action, child.Lineage.RetryOf, "", "")
		decision.Intent = &intent

		finding := &view.Findings[0]
		run := observation.WorkflowRun{
			Repository: finding.Repository, ID: 88, Attempt: 5,
			HeadSHA: strings.Repeat("a", 40), WorkflowKind: "native", Path: ".github/workflows/test.yml",
		}
		finding.SourceURL, finding.Fingerprint = run.AttemptURL(), "failed-run:native:"+run.HeadSHA
		view.Observations.FailedRuns = []observation.WorkflowRun{run}
	}

	child.Budget.UsedIterations = route.UsedIterations
	decision.Lineage = child.Lineage
	route.Decision = decision

	return view, route
}

func repairAnnouncement(t *testing.T, route OperatorRoute, actor int64, id int64) repairRun {
	t.Helper()

	binding, err := route.binding()
	if err != nil {
		t.Fatalf("bind repair announcement: %v", err)
	}

	title, err := operation.RepairRunName(operation.RunNameBinding{
		OperationID: binding.OperationID, Subject: binding.Subject, Lineage: binding.Lineage,
		RequestID: binding.RequestID, RepairIteration: binding.RepairIteration,
	})
	if err != nil {
		t.Fatalf("format repair announcement: %v", err)
	}

	run := repairRun{ID: id, Title: title, Event: "workflow_dispatch", Branch: repairRef}
	run.Actor.Login, run.Actor.ID, run.HeadRepository.Name = operation.AutomaticRepairActor, actor, routingController

	return run
}

func TestOperatorRepairReplaysLostResponseWithoutDuplicate(t *testing.T) {
	t.Parallel()

	view, route := operatorRepairFixture(operation.ActionRevise)
	wrongBot := repairAnnouncement(t, route, 42, 50)
	total := 1

	fake := &operatorRoutingFixture{
		pages: []operatorRunPage{{Total: &total, Runs: []repairRun{wrongBot}}}, dispatch: errAmbiguousDispatch,
	}
	if _, err := RouteOperatorRepair(t.Context(), fake, routingController, view, route); !errors.Is(err, errAmbiguousDispatch) {
		t.Fatalf("dispatch loss = %v", err)
	}

	fake.pages[0].Runs = append(fake.pages[0].Runs, repairAnnouncement(t, route, operation.AutomaticRepairActorID, 51))
	total++

	outcome, err := RouteOperatorRepair(t.Context(), fake, routingController, view, route)
	if err != nil || outcome != RouteAlreadyDispatched || len(fake.posts) != 1 || len(fake.requests) != 2 {
		t.Fatalf("replay = (%s, %v), posts = %d, searches = %d", outcome, err, len(fake.posts), len(fake.requests))
	}

	post := fake.posts[0]
	if len(post) != 12 || post["operation_id"] != route.OperationID || post["iteration"] != "2" ||
		post["parent_operation_id"] != "op-previous" || post["retry_of"] != "-" || post["guidance"] != route.Guidance ||
		post["classification_evidence_json"] != "[]" {
		t.Errorf("revision payload = %v", post)
	}
}

func TestOperatorRepairRequiresCompleteHistory(t *testing.T) {
	t.Parallel()

	view, route := operatorRepairFixture(operation.ActionRetry)
	total, capCount, zero := 101, 1000, 0

	fullPage := make([]repairRun, repairRunPageSize)
	for index := range fullPage {
		fullPage[index] = repairAnnouncement(t, route, 42, int64(index+1))
	}

	tests := []struct {
		name    string
		pages   []operatorRunPage
		outcome RouteOutcome
		err     error
	}{
		{name: "missing total", pages: []operatorRunPage{{Runs: []repairRun{}}}, err: errRepairRunHistory},
		{name: "missing runs", pages: []operatorRunPage{{Total: &zero}}, err: errRepairRunHistory},
		{name: "short history", pages: []operatorRunPage{{Total: &total, Runs: fullPage[:1]}}, err: errRepairRunHistory},
		{name: "capped", pages: []operatorRunPage{{Total: &capCount, Runs: fullPage}}, err: errRepairRunLimit},
		{name: "duplicate between pages", pages: []operatorRunPage{
			{Total: &total, Runs: fullPage}, {Total: &total, Runs: fullPage[:1]},
		}, err: errRepairRunHistory},
		{name: "existing repair on second page", pages: []operatorRunPage{
			{Total: &total, Runs: fullPage},
			{Total: &total, Runs: []repairRun{repairAnnouncement(t, route, operation.AutomaticRepairActorID, 101)}},
		}, outcome: RouteAlreadyDispatched},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &operatorRoutingFixture{pages: test.pages}

			outcome, err := RouteOperatorRepair(t.Context(), fake, routingController, view, route)
			if !errors.Is(err, test.err) || outcome != test.outcome || len(fake.posts) != 0 {
				t.Errorf("route = (%s, %v), posts = %d", outcome, err, len(fake.posts))
			}
		})
	}
}

func TestOperatorRepairBindsRequestAndFreshRetryBudget(t *testing.T) {
	t.Parallel()

	view, route := operatorRepairFixture(operation.ActionRetry)
	total := 0
	fake := &operatorRoutingFixture{pages: []operatorRunPage{{Total: &total, Runs: []repairRun{}}}}

	outcome, err := RouteOperatorRepair(t.Context(), fake, routingController, view, route)
	if err != nil || outcome != RouteDispatched || len(fake.posts) != 1 {
		t.Fatalf("retry route = (%s, %v), posts = %d", outcome, err, len(fake.posts))
	}

	post := fake.posts[0]
	if post["iteration"] != "0" || post["retry_of"] != "op-previous" || post["parent_operation_id"] != "-" || post["request_id"] != route.Decision.RequestID {
		t.Errorf("retry payload = %v", post)
	}

	view.Operations[0].Status = operation.StatusRunning

	outcome, err = RouteOperatorRepair(t.Context(), fake, routingController, view, route)
	if err != nil || outcome != RouteNotPending || len(fake.requests) != 1 || len(fake.posts) != 1 {
		t.Fatalf("progressed route = (%s, %v), searches = %d, posts = %d", outcome, err, len(fake.requests), len(fake.posts))
	}
}

func TestOperatorRepairRejectsBindingMismatchesBeforeSearch(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*snapshot.Operation, *OperatorRoute){
		"guidance": func(_ *snapshot.Operation, route *OperatorRoute) { route.Guidance = "Different instructions." },
		"lineage":  func(child *snapshot.Operation, _ *OperatorRoute) { child.Lineage.ParentOperationID = "op-other" },
		"budget":   func(child *snapshot.Operation, _ *OperatorRoute) { child.Budget.UsedIterations = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			view, route := operatorRepairFixture(operation.ActionRevise)
			change(&view.Operations[0], &route)

			fake := &operatorRoutingFixture{}

			_, err := RouteOperatorRepair(t.Context(), fake, routingController, view, route)
			if !errors.Is(err, ErrInvalidReservation) || len(fake.requests) != 0 || len(fake.posts) != 0 {
				t.Errorf("route = %v, searches = %d posts = %d", err, len(fake.requests), len(fake.posts))
			}
		})
	}
}
