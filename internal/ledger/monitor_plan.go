package ledger

import (
	"context"
	"fmt"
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
	maxRepairs         = 5
	maxEffects         = 10
)

// MonitorPlan is the durable admission decision for one monitor run.
type MonitorPlan struct {
	SchemaVersion  string               `json:"schema_version"`
	Owner          operation.ClaimOwner `json:"owner"`
	Repairs        Matrix               `json:"repairs"`
	Effects        Matrix               `json:"effects"`
	Held           *Matrix              `json:"held,omitempty"`
	AlreadyOwned   int                  `json:"already_owned"`
	Deferred       int                  `json:"deferred"`
	MissingVerdict int                  `json:"missing_verdict"`
	CommitSHA      string               `json:"commit_sha,omitempty"`
}

// PlanMonitor admits only work still eligible at the verified publication head.
// A replay of the same run returns its plan, restricted to outstanding claims
// still owned by that run. No plan can change an existing operation's owner.
func (p *Publisher) PlanMonitor(ctx context.Context, runID int64, attempt int) (MonitorPlan, error) {
	if p.API == nil || p.VerifyHead == nil {
		return MonitorPlan{}, errPublisherAPI
	}

	source, err := p.API.verifyDirectRun(ctx, ResultHandoff{RunID: runID, RunAttempt: attempt, Phase: PhaseScan})
	if err != nil {
		return MonitorPlan{}, err
	}

	run := operation.Run{Repository: source.Repository, Workflow: source.Workflow, ID: runID, Attempt: attempt}
	for try := 1; try <= p.maxAttempts(); try++ {
		plan, retry, err := p.planMonitorAtHead(ctx, run, source.CreatedAt)
		if !retry || err != nil {
			return plan, err
		}

		if err := sleepContext(ctx, p.retryDelay(try)); err != nil {
			return MonitorPlan{}, err
		}
	}

	return MonitorPlan{}, ErrPublicationNotConfirmed
}

func (p *Publisher) planMonitorAtHead(ctx context.Context, run operation.Run, createdAt time.Time) (MonitorPlan, bool, error) {
	head, err := p.directHead(ctx)
	if err != nil {
		return MonitorPlan{}, false, err
	}

	base, err := p.loadForRun(ctx, head, createdAt, nil)
	if err != nil {
		return MonitorPlan{}, false, err
	}

	path := fmt.Sprintf("publication/monitor/%d.json", run.ID)

	plan, found, err := p.API.loadMonitorPlan(ctx, head, path, base.Dashboard, run)
	if found || err != nil {
		return plan, false, err
	}

	change, plan, err := applyMonitorPlan(base, run, path, p.Options)
	if err != nil {
		return MonitorPlan{}, false, err
	}

	commit, err := p.commitChange(ctx, head, change)
	if err != nil {
		return MonitorPlan{}, false, err
	}

	if err := p.API.updateDataRef(ctx, commit); err != nil {
		return MonitorPlan{}, true, nil
	}

	plan.CommitSHA = commit

	return plan, false, nil
}

func (a *GitAPI) loadMonitorPlan(ctx context.Context, head Head, path string, dashboard databranch.Dashboard, run operation.Run) (MonitorPlan, bool, error) {
	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return MonitorPlan{}, false, nil
	}

	if err != nil {
		return MonitorPlan{}, false, err
	}

	var plan MonitorPlan
	if err := decodeRecord(data, &plan); err != nil {
		return MonitorPlan{}, false, err
	}

	if plan.SchemaVersion != RecordSchemaVersion || plan.Owner.Validate() != nil || !plan.Owner.Owns(run) {
		return MonitorPlan{}, false, fmt.Errorf("%w: invalid existing monitor plan", ErrBindingConflict)
	}

	available := make(map[string]bool)
	for _, current := range dashboard.Operations {
		available[current.ID] = (!current.Status.Terminal() || current.ApplyNeedsReconciliation()) && current.Owner != nil && current.Owner.Owns(run)
	}

	plan.Repairs.Include = keepOwnedWork(plan.Repairs.Include, available)
	plan.Effects.Include = keepOwnedWork(plan.Effects.Include, available)
	plan.CommitSHA, err = a.recordCommit(ctx, head, path)

	return plan, err == nil, err
}

func keepOwnedWork(items []WorkItem, available map[string]bool) []WorkItem {
	return slices.DeleteFunc(items, func(item WorkItem) bool { return !available[item.ID] })
}

func applyMonitorPlan(base State, run operation.Run, path string, options Options) (Change, MonitorPlan, error) {
	state, err := cloneState(base)
	if err != nil {
		return Change{}, MonitorPlan{}, err
	}

	options = options.withDefaults()
	r := reduction{state: state, changes: make(map[string]Record), options: options, now: options.Now().UTC(), direct: true}
	plan := MonitorPlan{SchemaVersion: RecordSchemaVersion, Owner: *directOwner(run), Repairs: Matrix{Include: []WorkItem{}}, Effects: Matrix{Include: []WorkItem{}}}

	scan := state.Dashboard.LastScan
	if scan != nil && sameWorkflowRun(scan.Run, run) && scan.Run.Attempt <= run.Attempt {
		if err := r.reserveMonitorWork(&plan, scan); err != nil {
			return Change{}, MonitorPlan{}, err
		}
	}

	if options.HoldAdmission {
		// Keep the computed candidates for inspection without persisting the
		// cloned state's tentative operations or their dashboard projections.
		plan.Held = &Matrix{Include: append(slices.Clone(plan.Repairs.Include), plan.Effects.Include...)}
		plan.Repairs = Matrix{Include: []WorkItem{}}
		plan.Effects = Matrix{Include: []WorkItem{}}
		r.state, err = cloneState(base)
		if err != nil {
			return Change{}, MonitorPlan{}, err
		}
		r.changes = make(map[string]Record)
	}

	if err := putRecord(r.changes, path, plan); err != nil {
		return Change{}, MonitorPlan{}, err
	}

	change, err := r.finish(nil)

	return change, plan, err
}

func (r *reduction) reserveMonitorWork(plan *MonitorPlan, scan *databranch.Scan) error {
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

func (r *reduction) planRepairs(plan *MonitorPlan, scan *databranch.Scan) error {
	d := &r.state.Dashboard
	findings := slices.Clone(d.Findings)
	slices.SortFunc(findings, func(a, b observation.Finding) int {
		if order := a.FirstSeenAt.Compare(b.FirstSeenAt); order != 0 {
			return order
		}

		return strings.Compare(a.ID, b.ID)
	})

	for _, finding := range findings {
		if _, eligible := databranch.CurrentSourceDefect(finding, d.Classifications); !eligible || !databranch.HasCurrentRepairCoverage(scan, d.Coverage, finding) {
			continue
		}

		id := operation.AutomaticRepairID(finding.Repository, finding.ID)
		if _, exists := r.state.Operations[id]; exists {
			plan.AlreadyOwned++

			continue
		}

		if len(plan.Repairs.Include) >= maxRepairs {
			plan.Deferred++

			continue
		}

		child, err := r.reserveRepairClaim(finding, r.now, &plan.Owner)
		if err != nil {
			return err
		}

		plan.Repairs.Include = append(plan.Repairs.Include, WorkItem{ID: child.ID, Repository: child.Subject.Repository, Route: string(child.Kind)})
	}

	return nil
}

func (r *reduction) planEffects(plan *MonitorPlan, scan *databranch.Scan) error {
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

		id, _ := operation.AutomaticEffectIDs(action.Repository, action.FindingID)
		if _, exists := r.state.Operations[id]; exists {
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

		child, err := r.reserveEffect(index, scan, &plan.Owner)
		if err != nil {
			return err
		}

		plan.Effects.Include = append(plan.Effects.Include, WorkItem{ID: child.ID, Repository: child.Subject.Repository, Route: action.Kind})
	}

	return nil
}

func (r *reduction) storeClaim(child databranch.Operation) error {
	record := OperationRecord{SchemaVersion: RecordSchemaVersion, Operation: child, Events: []EventReference{}}
	r.state.Operations[child.ID] = record
	r.storeOperationProjection(child)

	return putRecord(r.changes, operationPath(child.ID), record)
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
