package recovery

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const (
	// MaxSweepEvents bounds one workflow's upload matrix. Remaining operations
	// stay outstanding and are considered first by their creation time on the
	// next scheduled sweep.
	MaxSweepEvents       = 50
	defaultLookback      = 7 * 24 * time.Hour
	maxRunListPages      = 10
	maxLookupDiagnostics = 5
)

var (
	errSweepInput        = errors.New("sweep requires GitHub, a controller repository and a recording sweep run")
	errSweepDataHead     = errors.New("data branch head is not a full commit SHA")
	errSweepBinding      = errors.New("run does not match the operation")
	controllerRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	commitSHA            = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	sweepIdentifier      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
)

// SweepGitHub is the read surface used to load one coherent data-branch
// snapshot and inspect Actions runs and attempts.
type SweepGitHub interface {
	Get(context.Context, string, any) error
	RawContents(context.Context, string, string, string) ([]byte, error)
}

// SweepRequest identifies one scheduled or dispatched recording sweep.
type SweepRequest struct {
	Repository string
	Recorder   operation.Run
	Lookback   time.Duration
}

// SweepResult contains recovered transitions and counts for the sweep summary.
// LookupDiagnostics samples the affected workflow names or operation IDs. The
// caller uploads each transition separately for the next drain-all publication.
type SweepResult struct {
	DashboardSHA       string
	Events             []operation.Envelope
	Outstanding        int
	Awaiting           int
	TruncatedWorkflows []string
	LookupIssues       int
	LookupDiagnostics  []string
}

// Sweeper reconciles outstanding dashboard operations with Actions run state.
type Sweeper struct {
	github SweepGitHub
	now    func() time.Time
}

// NewSweeper constructs a sweeper. A nil clock uses time.Now.
func NewSweeper(github SweepGitHub, now func() time.Time) *Sweeper {
	if now == nil {
		now = time.Now
	}

	return &Sweeper{github: github, now: now}
}

// Sweep checks the latest attempt associated with each pending or running
// operation. An active attempt remains awaiting reconciliation, as job timeouts
// do not bound the workflow's queue time. A completed attempt without a
// committed outcome maps to its Actions conclusion.
func (s *Sweeper) Sweep(ctx context.Context, request SweepRequest) (SweepResult, error) {
	if s.github == nil || !controllerRepository.MatchString(request.Repository) || request.Recorder.Repository != request.Repository ||
		request.Recorder.Workflow != "sweep.yml" || request.Recorder.ID <= 0 || request.Recorder.Attempt <= 0 {
		return SweepResult{}, errSweepInput
	}

	now := s.now().UTC()

	dashboard, sha, err := s.loadDashboard(ctx, request.Repository)
	if err != nil {
		return SweepResult{}, err
	}

	outstanding := outstandingOperations(dashboard)

	lookback := request.Lookback
	if lookback <= 0 {
		lookback = defaultLookback
	}

	cutoff := now.Add(-min(lookback, defaultLookback))

	// Known run IDs remain recoverable outside the discovery window. Search
	// by run name only for operations that have no registered run.
	workflows := make(map[string]bool)

	for _, op := range outstanding {
		if len(registeredRunIDs(op)) == 0 && !operation.UsesAutomaticEffectNamespace(op.ID) {
			workflows[workflowForKind(op.Kind)] = true
		}
	}

	result := SweepResult{DashboardSHA: sha, Outstanding: len(outstanding), Awaiting: len(outstanding)}
	byID := make(map[string][]actionsRun)

	for _, workflow := range slices.Sorted(maps.Keys(workflows)) {
		runs, truncated, err := s.listWorkflowRuns(ctx, request.Repository, workflow, cutoff)
		if err != nil {
			if !isMissingRunMetadata(err) {
				return SweepResult{}, err
			}

			result.recordLookupIssue(workflow)
		}

		if truncated {
			result.TruncatedWorkflows = append(result.TruncatedWorkflows, workflow)
		}

		for _, run := range runs {
			if path.Base(run.Path) != workflow {
				continue
			}

			if id := operationIDForRun(run); id != "" {
				byID[id] = append(byID[id], run)
			}

			if id := applyIDForDecisionRun(run); id != "" {
				byID[id] = append(byID[id], run)
			}
		}
	}

	for _, op := range outstanding {
		if len(result.Events) >= MaxSweepEvents {
			break
		}

		event, err := s.recoverOperation(ctx, request.Recorder, op, slices.Clone(byID[op.ID]))
		if err != nil {
			if !isMissingRunMetadata(err) && !errors.Is(err, errSweepBinding) && !errors.Is(err, errRunResponse) {
				return SweepResult{}, err
			}

			result.recordLookupIssue(op.ID)

			continue
		}

		if event.EventID != "" {
			result.Events = append(result.Events, event)
		}
	}

	result.Awaiting = result.Outstanding - len(result.Events)
	slices.SortFunc(result.Events, func(left, right operation.Envelope) int {
		return strings.Compare(left.OperationID+left.EventID, right.OperationID+right.EventID)
	})

	return result, nil
}

func (r *SweepResult) recordLookupIssue(subject string) {
	r.LookupIssues++
	if len(r.LookupDiagnostics) < maxLookupDiagnostics {
		r.LookupDiagnostics = append(r.LookupDiagnostics, operation.Diagnostic(subject))
	}
}

func (s *Sweeper) recoverOperation(ctx context.Context, recorder operation.Run, op snapshot.Operation, candidates []actionsRun) (operation.Envelope, error) {
	if operation.UsesAutomaticEffectNamespace(op.ID) {
		return s.recoverExactAutomatic(ctx, recorder, op)
	}

	for _, runID := range registeredRunIDs(op) {
		if !containsRun(candidates, runID) {
			run, err := s.workflowRun(ctx, recorder.Repository, runID, 0)
			if err != nil {
				return operation.Envelope{}, fmt.Errorf("load run %d for %s: %w", runID, op.ID, err)
			}

			if !runMatchesOperation(run, op) {
				return operation.Envelope{}, errSweepBinding
			}

			candidates = append(candidates, run)
		}
	}

	if len(candidates) == 0 {
		return operation.Envelope{}, nil
	}

	slices.SortFunc(candidates, compareActionRuns)
	latest := candidates[len(candidates)-1]

	// A listing is a snapshot. Reload before selecting the exact attempt so
	// a newer rerun is visible even if it postdates the list.
	current, err := s.workflowRun(ctx, recorder.Repository, latest.ID, 0)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("reload latest run for %s: %w", op.ID, err)
	}

	if !runMatchesOperation(current, op) {
		return operation.Envelope{}, errSweepBinding
	}

	if current.Status != "completed" {
		return operation.Envelope{}, nil
	}

	attempt, err := s.workflowRun(ctx, recorder.Repository, current.ID, current.Attempt)
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("load latest attempt for %s: %w", op.ID, err)
	}

	if !runMatchesOperation(attempt, op) {
		return operation.Envelope{}, errSweepBinding
	}

	if attempt.Status != "completed" || attempt.Conclusion == "" {
		return operation.Envelope{}, nil
	}

	event, err := operation.RecoveredRecord(expectedRecovery(op, attempt, recorder), operation.RecoveryOutcome(attempt.Conclusion), "")
	if err != nil {
		return operation.Envelope{}, fmt.Errorf("record %s attempt %d: %w", op.ID, attempt.Attempt, err)
	}

	return event, nil
}

// recoverExactAutomatic reads only the attempt that held write authority.
func (s *Sweeper) recoverExactAutomatic(ctx context.Context, recorder operation.Run, op snapshot.Operation) (operation.Envelope, error) {
	for _, phase := range op.Phases {
		if phase.Run.Workflow != operation.AutomaticEffectWorkflow || phase.Status != snapshot.PhaseInProgress {
			continue
		}

		run, err := s.workflowRun(ctx, recorder.Repository, phase.Run.ID, phase.Run.Attempt)
		if err != nil {
			return operation.Envelope{}, fmt.Errorf("load admitted run %d/%d for %s: %w", phase.Run.ID, phase.Run.Attempt, op.ID, err)
		}

		if !runMatchesOperation(run, op) {
			return operation.Envelope{}, errSweepBinding
		}

		if run.Status == "completed" && run.Conclusion != "" {
			return operation.RecoveredRecord(expectedRecovery(op, run, recorder), operation.RecoveryOutcome(run.Conclusion), "")
		}
	}

	return operation.Envelope{}, nil
}

func runMatchesOperation(run actionsRun, op snapshot.Operation) bool {
	if op.Kind == operation.KindApply {
		if operation.UsesAutomaticEffectNamespace(op.ID) {
			binding, err := operation.ParseAutomaticEffectRunName(run.DisplayTitle)

			return path.Base(run.Path) == operation.AutomaticEffectWorkflow && err == nil && op.Intent != nil &&
				binding.OperationID == op.ID && binding.Subject == op.Subject && binding.Lineage == op.Lineage &&
				binding.RequestID == op.RequestID && binding.IntentDigest == op.Intent.Digest()
		}

		if path.Base(run.Path) == "decision.yml" {
			return applyIDForDecisionRun(run) == op.ID
		}

		return path.Base(run.Path) == "apply.yml" && operationIDForRun(run) == op.ID
	}

	return path.Base(run.Path) == workflowForKind(op.Kind) && operationIDForRun(run) == op.ID
}

func (s *Sweeper) loadDashboard(ctx context.Context, repository string) (snapshot.Dashboard, string, error) {
	var reference struct {
		Object struct {
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"object"`
	}
	if err := s.github.Get(ctx, "repos/"+repository+"/git/ref/heads/data", &reference); err != nil {
		return snapshot.Dashboard{}, "", fmt.Errorf("resolve data branch: %w", err)
	}

	if reference.Object.Type != "commit" || !commitSHA.MatchString(reference.Object.SHA) {
		return snapshot.Dashboard{}, "", fmt.Errorf("%w: got type %q SHA %q", errSweepDataHead, reference.Object.Type, reference.Object.SHA)
	}

	sha := strings.ToLower(reference.Object.SHA)

	data, err := s.github.RawContents(ctx, repository, "dashboard.json", sha)
	if err != nil {
		return snapshot.Dashboard{}, "", fmt.Errorf("fetch dashboard at %s: %w", sha, err)
	}

	dashboard, err := snapshot.DecodeDashboard(data)
	if err != nil {
		return snapshot.Dashboard{}, "", fmt.Errorf("decode dashboard at %s: %w", sha, err)
	}

	return dashboard, sha, nil
}

func outstandingOperations(dashboard snapshot.Dashboard) []snapshot.Operation {
	operations := make([]snapshot.Operation, 0)

	for _, op := range dashboard.Operations {
		if op.Status == operation.StatusPending || op.Status == operation.StatusRunning {
			operations = append(operations, op)
		}
	}

	slices.SortFunc(operations, func(left, right snapshot.Operation) int {
		if compared := left.CreatedAt.Compare(right.CreatedAt); compared != 0 {
			return compared
		}

		return strings.Compare(left.ID, right.ID)
	})

	return operations
}

func containsRun(runs []actionsRun, id int64) bool {
	return slices.ContainsFunc(runs, func(run actionsRun) bool { return run.ID == id })
}

func registeredRunIDs(op snapshot.Operation) []int64 {
	ids := make([]int64, 0, len(op.Phases))
	for _, phase := range op.Phases {
		if phase.Run.ID > 0 && !slices.Contains(ids, phase.Run.ID) {
			ids = append(ids, phase.Run.ID)
		}
	}

	return ids
}
