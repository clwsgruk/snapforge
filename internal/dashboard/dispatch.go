package dashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// ErrActionRefused reports a request that is not allowed by the current snapshot.
	ErrActionRefused = errors.New("dashboard action refused")
	// ErrRequestConflict reports reuse of a request ID for different inputs.
	ErrRequestConflict = errors.New("request ID was already used for another action")
)

// DispatchClient is the operator App's workflow-dispatch capability.
type DispatchClient interface {
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
}

// DispatchClientProvider returns a client with a fresh installation token.
type DispatchClientProvider interface {
	DispatchClient(context.Context) (DispatchClient, error)
}

// DispatchClientProviderFunc adapts a function to DispatchClientProvider.
type DispatchClientProviderFunc func(context.Context) (DispatchClient, error)

// DispatchClient calls f.
func (f DispatchClientProviderFunc) DispatchClient(ctx context.Context) (DispatchClient, error) {
	return f(ctx)
}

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
// in-flight map collapses concurrent duplicate clicks; the request identity in
// the run name supplies durable replay protection after a restart.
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
	workflow    string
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

// NewRequestID returns a cryptographically random identifier safe for the
// operation and run-name alphabets.
func NewRequestID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate request ID: %w", err)
	}

	return "req-" + hex.EncodeToString(value[:]), nil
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

	workflow, inputs, subjectID, err := d.inputs(view, request)
	if err != nil {
		return Submission{}, err
	}

	client, err := d.clients.DispatchClient(ctx)
	if err != nil {
		return Submission{}, fmt.Errorf("create operator dispatch client: %w", err)
	}

	if request.Reconcile && directWorkflowEnabled(view) {
		if err := d.rerunDecision(ctx, client, view, request); err != nil {
			return Submission{}, err
		}
	} else {
		if previous := d.handled[request.RequestID]; !request.Reconcile && previous.workflow != "" && previous.workflow != workflow {
			return Submission{}, fmt.Errorf("%w: an earlier dispatch to %s has an unknown outcome", ErrActionRefused, previous.workflow)
		}

		if err := client.DispatchWorkflow(ctx, d.repository, workflow, d.ref, inputs); err != nil {
			if !request.Reconcile {
				d.handled[request.RequestID] = dispatchResult{fingerprint: fingerprint, workflow: workflow}
			}

			return Submission{}, err
		}
	}

	submission := Submission{
		RequestID: request.RequestID, Action: request.Action, SubjectID: subjectID, State: "submitted", SubmittedAt: d.now().UTC(),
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

func (d *Dispatcher) inputs(view View, request DispatchRequest) (string, map[string]string, string, error) {
	if !view.Trusted || view.Stale || !view.MutationsEnabled {
		return "", nil, "", fmt.Errorf("%w: snapshot is stale, untrusted, or read-only", ErrActionRefused)
	}

	if !operation.ValidAction(request.Action) || !operation.ValidIdentifier(request.RequestID) || !operation.IsDiagnostic(request.RequestID) || !operation.ValidOperator(d.actor) {
		return "", nil, "", fmt.Errorf("%w: invalid action, request ID, or operator", ErrActionRefused)
	}

	if !operation.IsDiagnostic(request.Guidance) || request.Action != operation.ActionRevise && request.Guidance != "" {
		return "", nil, "", fmt.Errorf("%w: guidance must be redacted, bounded text used only for revision", ErrActionRefused)
	}

	if request.Action == operation.ActionScan {
		if request.Reconcile || request.SubjectID != "" || request.BindingHash != "" || request.Guidance != "" {
			return "", nil, "", fmt.Errorf("%w: scan accepts only a request ID", ErrActionRefused)
		}

		if directWorkflowEnabled(view) {
			return operation.MonitorWorkflow, map[string]string{"request_id": request.RequestID, "actor": d.actor}, "", nil
		}

		return "monitor.yml", map[string]string{"request_id": request.RequestID, "actor": d.actor}, "", nil
	}

	target, err := dispatchTargetForRequest(view, request)
	if err != nil {
		return "", nil, "", err
	}

	intent := operation.NewIntent(request.Action, target.id, request.BindingHash, request.Guidance)
	if err := intent.Validate(operation.KindDecision); err != nil {
		return "", nil, "", fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	operationID, err := operation.IDForRequest(operation.KindDecision, request.RequestID)
	if err != nil {
		return "", nil, "", fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	if directWorkflowEnabled(view) {
		if request.Action == operation.ActionRevise && strings.TrimSpace(request.Guidance) == "" {
			return "", nil, "", fmt.Errorf("%w: revision guidance is required", ErrActionRefused)
		}

		return "decision.yml", map[string]string{
			"request_id": request.RequestID, "action": string(request.Action), "subject_id": target.id,
			"expected_binding": request.BindingHash, "actor": d.actor, "guidance": request.Guidance,
		}, target.id, nil
	}

	subject := target.subject
	lineage := target.lineage

	runName, err := operation.DecisionRunName(operation.KindDecision, subject, lineage, request.RequestID, d.actor, intent.Digest())
	if err != nil {
		return "", nil, "", fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	applyOperationID, err := operation.IDForRequest(operation.KindApply, request.RequestID)
	if err != nil {
		return "", nil, "", fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	inputs := map[string]string{
		"run_name": runName, "operation_id": operationID, "apply_operation_id": applyOperationID,
		"request_id": request.RequestID,
		"action":     string(request.Action), "subject_id": target.id, "action_id": subject.ActionID, "expected_binding": request.BindingHash,
		"actor": d.actor, "repository": subject.Repository, "finding_id": subject.FindingID,
		"proposal_id": subject.ProposalID, "parent_operation_id": lineage.ParentOperationID, "retry_of": lineage.RetryOf,
	}

	if request.Action == operation.ActionRevise || request.Action == operation.ActionRetry {
		repair, err := d.repairInputs(view, request, target)
		if err != nil {
			return "", nil, "", err
		}

		maps.Copy(inputs, repair)
	}

	if request.Guidance != "" {
		inputs["guidance"] = request.Guidance
	}

	return "decision.yml", inputs, target.id, nil
}

type dispatchTarget struct {
	id      string
	subject operation.Subject
	lineage operation.Lineage
	review  *databranch.ProposalReview
}

func dispatchTargetForRequest(view View, request DispatchRequest) (dispatchTarget, error) {
	if request.Reconcile {
		return resumeTarget(view, request)
	}

	return boundTarget(view, request)
}

func boundTarget(view View, request DispatchRequest) (dispatchTarget, error) {
	if !operation.DecisionAction(request.Action) || !operation.ValidIdentifier(request.SubjectID) ||
		request.BindingHash != "" && !operation.ValidIdentifier(request.BindingHash) {
		return dispatchTarget{}, fmt.Errorf("%w: decision requires a valid action, subject, and binding", ErrActionRefused)
	}

	allowed := false

	for _, control := range view.AllowedControls {
		if control.Enabled && control.Action == string(request.Action) && control.SubjectID == request.SubjectID &&
			control.BindingHash == request.BindingHash {
			allowed = true

			break
		}
	}

	if !allowed {
		return dispatchTarget{}, fmt.Errorf("%w: action is not an allowed control at this snapshot", ErrActionRefused)
	}

	for _, action := range view.PendingActions {
		if action.ID == request.SubjectID && action.BindingHash == request.BindingHash &&
			(action.State == databranch.ActionPending || action.State == databranch.ActionSubmitted && action.RequestID == request.RequestID) {
			return dispatchTarget{
				id: action.ID,
				subject: operation.Subject{
					Repository: action.Repository, FindingID: action.FindingID, ProposalID: action.ProposalID, ActionID: action.ID,
				},
				lineage: operation.Lineage{ParentOperationID: action.OperationID}, review: action.Review,
			}, nil
		}
	}

	if request.Action == operation.ActionRetry && request.BindingHash == "" {
		for _, op := range view.Operations {
			if op.ID == request.SubjectID && op.Kind == operation.KindRepair && op.Status.Terminal() && op.OperatorRetryAllowed {
				return dispatchTarget{id: op.ID, subject: op.Subject, lineage: operation.Lineage{RetryOf: op.ID}}, nil
			}
		}
	}

	return dispatchTarget{}, fmt.Errorf("%w: pending action or binding is stale", ErrActionRefused)
}

func directWorkflowEnabled(view View) bool {
	var workflow string

	return view.Trusted && json.Unmarshal(view.Configuration["monitor_workflow"], &workflow) == nil &&
		workflow == operation.MonitorWorkflow
}

// rerunDecision re-enters only failed jobs of the durable owner so successful
// producers retain their original handoff to an interrupted publisher.
func (d *Dispatcher) rerunDecision(ctx context.Context, client DispatchClient, view View, request DispatchRequest) error {
	var id string
	if request.Action == operation.ActionRetry || request.Action == operation.ActionRevise {
		id, _ = operation.RepairIDForRequest(request.Action, request.RequestID)
	} else {
		id, _ = operation.IDForRequest(operation.KindApply, request.RequestID)
	}

	api, ok := client.(interface {
		Do(context.Context, string, string, any) error
	})
	if !ok {
		return fmt.Errorf("%w: operator client cannot rerun a controller job", ErrActionRefused)
	}

	for _, child := range view.Operations {
		if child.ID == id && child.Owner != nil && child.Owner.Validate() == nil &&
			child.Owner.Run.Repository == d.repository && child.Owner.Run.Workflow == "decision.yml" {
			path := fmt.Sprintf("repos/%s/actions/runs/%d/rerun-failed-jobs", d.repository, child.Owner.Run.ID)

			return api.Do(ctx, http.MethodPost, path, nil)
		}
	}

	return fmt.Errorf("%w: unresolved operation has no verified decision run", ErrActionRefused)
}
