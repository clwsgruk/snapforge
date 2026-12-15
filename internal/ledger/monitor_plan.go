package ledger

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	maxClassifications = 5
	maxRepairs         = databranch.MaxRepairs
	maxEffects         = databranch.MaxEffects
)

// PlanMonitor admits only work still eligible at the verified publication head.
// A replay of the same run returns its plan, restricted to outstanding claims
// still owned by that run. No plan can change an existing operation's owner.
func (p *Publisher) PlanMonitor(ctx context.Context, runID int64, attempt int) (databranch.MonitorPlan, error) {
	if p.API == nil || p.VerifyHead == nil {
		return databranch.MonitorPlan{}, errPublisherAPI
	}

	source, err := p.API.verifyDirectRun(ctx, databranch.ResultHandoff{RunID: runID, RunAttempt: attempt, Phase: databranch.PhaseScan})
	if err != nil {
		return databranch.MonitorPlan{}, err
	}

	run := operation.Run{Repository: source.Repository, Workflow: source.Workflow, ID: runID, Attempt: attempt}

	return atVerifiedHead(ctx, p, func(head Head) (databranch.MonitorPlan, bool, error) {
		return p.planMonitorAtHead(ctx, head, run, source.CreatedAt)
	})
}

func (p *Publisher) planMonitorAtHead(ctx context.Context, head Head, run operation.Run, createdAt time.Time) (databranch.MonitorPlan, bool, error) {
	base, err := p.loadForRun(ctx, head, createdAt, nil)
	if err != nil {
		return databranch.MonitorPlan{}, false, err
	}

	path := databranch.MonitorPlanPath(run.ID)

	plan, found, err := p.API.loadMonitorPlan(ctx, head, path, base.Dashboard, run)
	if found || err != nil {
		return plan, false, err
	}

	change, plan, err := applyMonitorPlan(base, run, path, p.Options)
	if err != nil {
		return databranch.MonitorPlan{}, false, err
	}

	plan.CommitSHA, err = p.advance(ctx, head, change, nil)

	return plan, plan.CommitSHA == "", err
}

func (a *GitAPI) loadMonitorPlan(ctx context.Context, head Head, path string, dashboard databranch.Dashboard, run operation.Run) (databranch.MonitorPlan, bool, error) {
	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return databranch.MonitorPlan{}, false, nil
	}

	if err != nil {
		return databranch.MonitorPlan{}, false, err
	}

	plan, err := databranch.DecodeMonitorPlan(data, run)
	if err != nil {
		return databranch.MonitorPlan{}, false, err
	}

	retainOwnedWork(&plan, dashboard, run)
	plan.CommitSHA, err = a.recordCommit(ctx, head, path)

	return plan, err == nil, err
}

func retainOwnedWork(plan *databranch.MonitorPlan, dashboard databranch.Dashboard, run operation.Run) {
	dismissed := dashboard.DismissedRepairs()
	available := make(map[string]bool)

	for _, current := range dashboard.Operations {
		if !current.Owner.Authorizes(run) || (current.Status.Terminal() && !current.ApplyNeedsReconciliation()) {
			continue
		}

		if current.Kind == operation.KindRepair && current.RequestID == "" {
			subject := operation.Subject{Repository: current.Subject.Repository, FindingID: current.Subject.FindingID}
			available[current.ID] = current.Status == operation.StatusPending && !dismissed[subject] && !dashboard.RepairCovered(subject, current.ID)

			continue
		}

		available[current.ID] = true
	}

	plan.Repairs.Include = keepOwnedWork(plan.Repairs.Include, available)
	plan.Effects.Include = keepOwnedWork(plan.Effects.Include, available)
}

func keepOwnedWork(items []databranch.WorkItem, available map[string]bool) []databranch.WorkItem {
	return slices.DeleteFunc(items, func(item databranch.WorkItem) bool { return !available[item.ID] })
}

func applyMonitorPlan(base State, run operation.Run, path string, options Options) (Change, databranch.MonitorPlan, error) {
	state, err := cloneState(base)
	if err != nil {
		return Change{}, databranch.MonitorPlan{}, err
	}

	options = options.withDefaults()
	r := reduction{state: state, changes: make(map[string]Record), options: options, now: options.Now().UTC()}
	plan := databranch.MonitorPlan{SchemaVersion: databranch.RecordSchemaVersion, Owner: *directOwner(run), Repairs: databranch.Matrix{Include: []databranch.WorkItem{}}, Effects: databranch.Matrix{Include: []databranch.WorkItem{}}}

	scan := state.Dashboard.LastScan
	if scan != nil && sameWorkflowRun(scan.Run, run) && scan.Run.Attempt <= run.Attempt {
		if err := r.reserveMonitorWork(&plan, scan); err != nil {
			return Change{}, databranch.MonitorPlan{}, err
		}
	}

	if options.HoldAdmission {
		// Keep the computed candidates for inspection without persisting the
		// cloned state's tentative operations or their dashboard projections.
		plan.Held = &databranch.Matrix{Include: append(slices.Clone(plan.Repairs.Include), plan.Effects.Include...)}
		plan.Repairs = databranch.Matrix{Include: []databranch.WorkItem{}}
		plan.Effects = databranch.Matrix{Include: []databranch.WorkItem{}}

		r.state, err = cloneState(base)
		if err != nil {
			return Change{}, databranch.MonitorPlan{}, err
		}

		r.changes = make(map[string]Record)
	}

	if err := putRecord(r.changes, path, plan); err != nil {
		return Change{}, databranch.MonitorPlan{}, err
	}

	change, err := r.finish()

	return change, plan, err
}

func (r *reduction) reserveMonitorWork(plan *databranch.MonitorPlan, scan *databranch.Scan) error {
	if err := r.planRepairs(plan, scan); err != nil {
		return err
	}

	if err := r.planEffects(plan, scan); err != nil {
		return err
	}

	for _, current := range r.state.Dashboard.Operations {
		if current.Kind == operation.KindClassify && current.Owner != nil && current.Owner.Owns(scan.Run) && !current.Status.Terminal() {
			plan.MissingVerdict++
		}
	}

	r.projectOperatorControls()

	return nil
}

func (r *reduction) planRepairs(plan *databranch.MonitorPlan, scan *databranch.Scan) error {
	d := &r.state.Dashboard
	findings := slices.Clone(d.Findings)
	slices.SortFunc(findings, func(a, b observation.Finding) int {
		if order := a.FirstSeenAt.Compare(b.FirstSeenAt); order != 0 {
			return order
		}

		return strings.Compare(a.ID, b.ID)
	})

	dismissals := d.DismissedRepairs()

	for _, finding := range findings {
		if _, eligible := databranch.CurrentSourceDefect(finding, d.Classifications); !eligible || !databranch.HasCurrentRepairCoverage(scan, d.Coverage, finding) {
			continue
		}

		subject := operation.Subject{Repository: finding.Repository, FindingID: finding.ID}
		if dismissals[subject] {
			continue
		}

		id := operation.AutomaticRepairID(finding.Repository, finding.ID)
		if _, exists := r.state.projectedOperation(id); exists {
			plan.AlreadyOwned++

			continue
		}

		if r.options.DeferredRepair.ObservedOpen(id, finding.Repository, d.Observations.PullRequests) {
			plan.DeferredRepair = r.options.DeferredRepair
			plan.Deferred++

			continue
		}

		if len(plan.Repairs.Include) >= maxRepairs || d.RepairCovered(subject, "") {
			plan.Deferred++

			continue
		}

		child, err := r.reserveRepairClaim(finding, id, r.now, &plan.Owner)
		if err != nil {
			return err
		}

		plan.Repairs.Include = append(plan.Repairs.Include, databranch.WorkItem{ID: child.ID, Repository: child.Subject.Repository, Route: string(child.Kind)})
	}

	return nil
}

func (r *reduction) planEffects(plan *databranch.MonitorPlan, scan *databranch.Scan) error {
	d := &r.state.Dashboard

	indices := make([]int, len(d.PendingActions))
	for i := range indices {
		indices[i] = i
	}

	slices.SortFunc(indices, func(i, j int) int {
		a, b := d.PendingActions[i], d.PendingActions[j]
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}

		return strings.Compare(a.ID, b.ID)
	})

	for _, index := range indices {
		action := d.PendingActions[index]
		if !operation.AutomaticEffectAction(operation.Action(action.Kind)) || !databranch.AutomaticEffectCurrent(*d, action) {
			continue
		}

		child := r.effectClaim(action, scan.OperationID, &plan.Owner)
		if _, exists := r.state.projectedOperation(child.ID); exists {
			plan.AlreadyOwned++

			continue
		}

		if action.State != databranch.ActionPending || !noticeDue(*d, action, r.now) {
			continue
		}

		if len(plan.Effects.Include) >= maxEffects {
			plan.Deferred++

			continue
		}

		if err := r.storeClaim(child); err != nil {
			return err
		}

		action.State, action.RequestID, action.OperationID, action.SubmittedAt = databranch.ActionSubmitted, child.RequestID, scan.OperationID, r.now
		d.PendingActions[index] = action
		plan.Effects.Include = append(plan.Effects.Include, databranch.WorkItem{ID: child.ID, Repository: child.Subject.Repository, Route: action.Kind})
	}

	return nil
}

func (r *reduction) storeClaim(child databranch.Operation) error {
	record := databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: child, Events: []databranch.EventReference{}}
	r.state.Operations[child.ID] = record
	r.storeOperationProjection(child)

	return putRecord(r.changes, databranch.OperationPath(child.ID), record)
}

func noticeDue(d databranch.Dashboard, action databranch.PendingAction, now time.Time) bool {
	if action.Kind != string(operation.ActionNotify) {
		return true
	}

	if action.Effect == nil {
		return false
	}

	switch action.Effect.IssueKind {
	case "issue":
		return slices.ContainsFunc(d.Observations.TestingIssues, func(issue observation.Issue) bool {
			return issue.Repository == action.Repository && issue.Number == action.Effect.IssueNumber && oldEnoughForNotice(issue.CreatedAt, now)
		})
	case "pull-request":
		return slices.ContainsFunc(d.Observations.PullRequests, func(pr observation.PullRequest) bool {
			return pr.Repository == action.Repository && pr.Number == action.Effect.IssueNumber && oldEnoughForNotice(pr.CreatedAt, now)
		})
	default:
		return false
	}
}

func oldEnoughForNotice(createdAt string, now time.Time) bool {
	created, err := time.Parse(time.RFC3339, createdAt)

	return err == nil && !now.Before(created.Add(operation.FYICooldown))
}
