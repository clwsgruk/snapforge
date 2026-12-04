package ledger

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// A completion certifies that remediation jobs have settled. Each effect's
// signed receipt remains authoritative about what happened at the target.
type monitorCompletion struct {
	Run        operation.Run `json:"run"`
	RecordedBy operation.Run `json:"recorded_by"`
	RecordedAt time.Time     `json:"recorded_at"`
}

func (a *GitAPI) monitorCompleted(ctx context.Context, head Head, run operation.Run) (bool, error) {
	data, err := a.fileAtPath(ctx, databranch.LatestMonitorCompletionPath(run.ID), head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	var completion monitorCompletion
	if err := databranch.DecodeRecord(data, &completion); err != nil {
		return false, err
	}

	if !sameWorkflowRun(completion.Run, run) || completion.Run.Attempt <= 0 || completion.RecordedAt.IsZero() {
		return false, ErrBindingConflict
	}

	return completion.Run.Attempt >= run.Attempt, nil
}

// FinishMonitor publishes the trusted workflow's final handoff after the
// report job has joined all remediation jobs, regardless of their outcomes.
func (p *Publisher) FinishMonitor(ctx context.Context, id int64, attempt int) (string, error) {
	if p.API == nil || p.VerifyHead == nil {
		return "", errPublisherAPI
	}

	source, err := p.API.verifyDirectRun(ctx, databranch.ResultHandoff{Phase: databranch.PhaseScan, RunID: id, RunAttempt: attempt})
	if err != nil {
		return "", err
	}

	run := operation.Run{Repository: source.Repository, Workflow: source.Workflow, ID: id, Attempt: attempt}

	return atVerifiedHead(ctx, p, func(head Head) (string, bool, error) {
		path := databranch.LatestMonitorCompletionPath(id)

		done, err := p.API.monitorCompleted(ctx, head, run)
		if err != nil {
			return "", false, err
		}

		if done {
			sha, err := p.API.recordCommit(ctx, head, path)

			return sha, false, err
		}

		state, err := p.loadForRun(ctx, head, source.CreatedAt, nil)
		if err != nil {
			return "", false, err
		}

		sha, err := p.publishMonitorCompletions(ctx, state, run, []operation.Run{run}, nil)

		return sha, sha == "", err
	})
}

// recoverMonitorCompletions also covers cancellation before planning, when
// there may be no child claim for ordinary claim recovery to inspect.
func (p *Publisher) recoverMonitorCompletions(ctx context.Context, recorder operation.Run, createdAt time.Time) error {
	_, err := atVerifiedHead(ctx, p, func(head Head) (string, bool, error) {
		active, err := p.API.activeMonitors(ctx, head)
		if err != nil || len(active) == 0 {
			return "", false, err
		}

		completed, lookupErr := p.API.completedMonitors(ctx, recorder.Repository, active)
		if len(completed) == 0 {
			return "", false, lookupErr
		}

		state, err := p.loadForRun(ctx, head, createdAt, nil)
		if err != nil {
			return "", false, err
		}

		sha, err := p.publishMonitorCompletions(ctx, state, recorder, completed, func() (bool, error) {
			return p.API.stillCompleted(ctx, completed)
		})
		if sha != "" {
			return sha, false, lookupErr
		}

		return sha, true, err
	})

	return err
}

func (a *GitAPI) completedMonitors(ctx context.Context, repository string, active map[int64]databranch.MonitorReviews) ([]operation.Run, error) {
	var (
		completed []operation.Run
		failures  []error
	)

	for _, id := range slices.Sorted(maps.Keys(active)) {
		latest, err := a.workflowRun(ctx, id, 0)
		if err != nil {
			failures = append(failures, err)

			continue
		}

		run := operation.Run{Repository: repository, Workflow: operation.MonitorWorkflow, ID: id, Attempt: latest.Attempt}
		if latest.Attempt >= active[id].Attempt && completedAttempt(latest, run) {
			completed = append(completed, run)
		}
	}

	return completed, errors.Join(failures...)
}

func (p *Publisher) publishMonitorCompletions(ctx context.Context, state State, recorder operation.Run, runs []operation.Run, recheck func() (bool, error)) (string, error) {
	change, err := finishMonitorReviews(state, recorder, runs, p.Options)
	if err != nil {
		return "", err
	}

	return p.advance(ctx, state.Head, change, recheck)
}

func finishMonitorReviews(state State, recorder operation.Run, runs []operation.Run, options Options) (Change, error) {
	options = options.withDefaults()

	r := reduction{state: state, changes: make(map[string]Record), options: options, now: options.Now().UTC()}
	for _, run := range runs {
		if active, ok := state.ActiveMonitors[run.ID]; ok && active.Attempt <= run.Attempt {
			delete(state.ActiveMonitors, run.ID)

			r.monitorsChanged = true
		}

		path := databranch.MonitorCompletionPath(run.ID, run.Attempt)

		completion := monitorCompletion{Run: run, RecordedBy: recorder, RecordedAt: r.now}
		if err := putRecord(r.changes, path, completion); err != nil {
			return Change{}, err
		}

		latest := databranch.LatestMonitorCompletionPath(run.ID)
		r.changes[latest] = Record{Path: latest, Content: r.changes[path].Content}
	}

	r.projectOperatorControls()

	return r.finish()
}

func completedAttempt(latest ActionsRun, run operation.Run) bool {
	return latest.ID == run.ID && latest.Attempt == run.Attempt && latest.Status == "completed" &&
		latest.Path == ".github/workflows/"+run.Workflow && latest.HeadRepository == run.Repository && operation.RecordedControllerRef("refs/heads/"+latest.HeadBranch)
}

func (a *GitAPI) stillCompleted(ctx context.Context, runs []operation.Run) (bool, error) {
	for _, run := range runs {
		latest, err := a.workflowRun(ctx, run.ID, 0)
		if err != nil || !completedAttempt(latest, run) {
			return false, err
		}
	}

	return true, nil
}
