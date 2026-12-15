package dashboard

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// ErrActionRefused reports a request that is not allowed by the current databranch.
	ErrActionRefused = errors.New("dashboard action refused")
	// ErrRequestConflict reports reuse of a request ID for different inputs.
	ErrRequestConflict = errors.New("request ID was already used for another action")
)

// DispatchClient is the operator App's workflow-dispatch capability.
type DispatchClient interface {
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
	RerunFailedJobs(context.Context, string, int64) error
}

// DispatchClientProvider returns a client with a fresh installation token.
type DispatchClientProvider func(context.Context) (DispatchClient, error)

// DispatchRequest is one same-origin operator submission. RequestID remains
// stable across browser retries and is the durable deduplication identity.
type DispatchRequest struct {
	RequestID   string           `json:"request_id"`
	Action      operation.Action `json:"action"`
	SubjectID   string           `json:"subject_id,omitempty"`
	BindingHash string           `json:"expected_binding,omitempty"`
	Guidance    string           `json:"guidance,omitempty"`
	Reconcile   bool             `json:"reconcile,omitempty"`
}

// Submission acknowledges dispatch, not completion. The operation carrying the
// same request ID in a later snapshot is the authoritative outcome.
type Submission struct {
	RequestID   string           `json:"request_id"`
	Action      operation.Action `json:"action"`
	SubjectID   string           `json:"subject_id,omitempty"`
	State       string           `json:"state"`
	SubmittedAt time.Time        `json:"submitted_at"`
}

// DispatcherOptions configures the fixed controller repository and trusted ref.
type DispatcherOptions struct {
	Repository string
	Ref        string
	Actor      string
	Now        func() time.Time
}

// Dispatcher validates and deduplicates operator workflow dispatches. Its
// in-flight map collapses concurrent duplicate clicks. Published operations
// retain the request identity after a restart.
type Dispatcher struct {
	clients    DispatchClientProvider
	repository string
	ref        string
	actor      string
	now        func() time.Time

	mu      sync.Mutex
	handled map[string]dispatchResult
}

type dispatchResult struct {
	fingerprint string
	submission  Submission
}

// NewDispatcher constructs an operator App dispatcher.
func NewDispatcher(clients DispatchClientProvider, options DispatcherOptions) *Dispatcher {
	now := options.Now
	if now == nil {
		now = time.Now
	}

	return &Dispatcher{
		clients: clients, repository: options.Repository, ref: options.Ref, actor: options.Actor,
		now: now, handled: make(map[string]dispatchResult),
	}
}

// Submit validates request against the current trusted view and dispatches its
// fixed workflow. An identical completed replay returns the original submission
// without another API call; reuse with different inputs fails closed.
func (d *Dispatcher) Submit(ctx context.Context, view View, request DispatchRequest) (Submission, error) {
	if request.RequestID == "" {
		return Submission{}, fmt.Errorf("%w: request_id is required", ErrActionRefused)
	}

	fingerprint := fmt.Sprintf("%q|%q|%q|%q", request.Action, request.SubjectID, request.BindingHash, request.Guidance)

	d.mu.Lock()
	defer d.mu.Unlock()

	if !request.Reconcile {
		if previous, ok := d.handled[request.RequestID]; ok {
			if previous.fingerprint != fingerprint {
				return Submission{}, ErrRequestConflict
			}

			if previous.submission.State != "" {
				return previous.submission, nil
			}
		}

		if submission, found, err := durableSubmission(view, request); found || err != nil {
			return submission, err
		}
	}

	plan, err := d.plan(view, request)
	if err != nil {
		return Submission{}, err
	}

	client, err := d.clients(ctx)
	if err != nil {
		return Submission{}, fmt.Errorf("create operator dispatch client: %w", err)
	}

	if request.Reconcile {
		err = client.RerunFailedJobs(ctx, d.repository, plan.runID)
	} else {
		err = client.DispatchWorkflow(ctx, d.repository, plan.workflow, d.ref, plan.inputs)
		if err != nil {
			d.handled[request.RequestID] = dispatchResult{fingerprint: fingerprint}
		}
	}

	if err != nil {
		return Submission{}, err
	}

	submission := Submission{
		RequestID: request.RequestID, Action: request.Action, SubjectID: request.SubjectID, State: "submitted", SubmittedAt: d.now().UTC(),
	}
	if !request.Reconcile {
		d.handled[request.RequestID] = dispatchResult{fingerprint: fingerprint, submission: submission}
	}

	return submission, nil
}

func durableSubmission(view View, request DispatchRequest) (Submission, bool, error) {
	if !view.Trusted || view.Stale {
		return Submission{}, false, nil
	}

	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance)
	for _, op := range view.Operations {
		if op.RequestID != request.RequestID || (op.Kind != operation.KindDecision && op.Kind != operation.KindScan) {
			continue
		}

		switch op.Kind {
		case operation.KindScan:
			if request.Action != operation.ActionScan || request.SubjectID != "" || request.BindingHash != "" || request.Guidance != "" {
				return Submission{}, false, ErrRequestConflict
			}
		case operation.KindDecision:
			if op.Intent == nil || *op.Intent != intent {
				return Submission{}, false, ErrRequestConflict
			}
		}

		return Submission{
			RequestID: request.RequestID, Action: request.Action, SubjectID: request.SubjectID,
			State: "submitted", SubmittedAt: op.CreatedAt,
		}, true, nil
	}

	return Submission{}, false, nil
}

type dispatchPlan struct {
	workflow string
	inputs   map[string]string
	runID    int64
}

func (d *Dispatcher) plan(view View, request DispatchRequest) (dispatchPlan, error) {
	if !view.Trusted || view.Stale || !view.MutationsEnabled {
		return dispatchPlan{}, fmt.Errorf("%w: snapshot is stale, untrusted, or read-only", ErrActionRefused)
	}

	if !operation.ValidAction(request.Action) || !operation.ValidIdentifier(request.RequestID) || !operation.IsDiagnostic(request.RequestID) || !operation.ValidOperator(d.actor) {
		return dispatchPlan{}, fmt.Errorf("%w: invalid action, request ID, or operator", ErrActionRefused)
	}

	if !operation.IsDiagnostic(request.Guidance) || request.Action != operation.ActionRevise && request.Guidance != "" {
		return dispatchPlan{}, fmt.Errorf("%w: guidance must be redacted, bounded text used only for revision", ErrActionRefused)
	}

	if !request.Reconcile && !slices.ContainsFunc(view.AllowedControls, func(control databranch.Control) bool {
		return control.Enabled && control.Action == string(request.Action) && control.SubjectID == request.SubjectID && control.BindingHash == request.BindingHash
	}) {
		return dispatchPlan{}, fmt.Errorf("%w: action is not an allowed control at this snapshot", ErrActionRefused)
	}

	if request.Action == operation.ActionScan {
		if request.Reconcile || request.SubjectID != "" || request.BindingHash != "" || request.Guidance != "" {
			return dispatchPlan{}, fmt.Errorf("%w: scan accepts only a request ID", ErrActionRefused)
		}

		return dispatchPlan{workflow: operation.MonitorWorkflow, inputs: map[string]string{"request_id": request.RequestID, "actor": d.actor}}, nil
	}

	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance)
	if err := intent.Validate(operation.KindDecision); err != nil {
		return dispatchPlan{}, fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	decisionID, err := operation.IDForRequest(operation.KindDecision, request.RequestID)
	if err != nil {
		return dispatchPlan{}, fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	if request.Action == operation.ActionRevise && strings.TrimSpace(request.Guidance) == "" {
		return dispatchPlan{}, fmt.Errorf("%w: revision guidance is required", ErrActionRefused)
	}

	if request.Reconcile {
		runID, err := d.resumeRun(view, request.RequestID, decisionID, intent)

		return dispatchPlan{runID: runID}, err
	}

	if !currentTarget(view, request) {
		return dispatchPlan{}, fmt.Errorf("%w: pending action or binding is stale", ErrActionRefused)
	}

	return dispatchPlan{workflow: "decision.yml", inputs: map[string]string{
		"request_id": request.RequestID, "action": string(request.Action), "subject_id": request.SubjectID,
		"expected_binding": request.BindingHash, "actor": d.actor, "guidance": request.Guidance,
	}}, nil
}

func currentTarget(view View, request DispatchRequest) bool {
	for _, action := range view.PendingActions {
		if action.ID == request.SubjectID && action.BindingHash == request.BindingHash &&
			(action.State == databranch.ActionPending || action.State == databranch.ActionSubmitted && action.RequestID == request.RequestID) {
			return true
		}
	}

	if request.Action.RepairReview() && request.BindingHash == "" {
		for _, op := range view.Operations {
			if op.ID == request.SubjectID && op.Kind == operation.KindRepair && op.Status.Terminal() && op.OperatorRetryAllowed {
				return true
			}
		}
	}

	return false
}
