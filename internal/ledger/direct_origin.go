package ledger

import (
	"context"
	"fmt"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ResultPhase names the trusted producer job's role in an outer workflow run.
type ResultPhase string

// Direct publication phases bind an artifact to the producing job role.
const (
	PhaseScan     ResultPhase = "scan"
	PhaseClassify ResultPhase = "classify"
	PhaseRepair   ResultPhase = "repair"
	PhaseStage    ResultPhase = "stage"
	PhaseEffect   ResultPhase = "effect"
	PhaseDecision ResultPhase = "decision"
	PhaseMeasure  ResultPhase = "measure"
	// PhaseRecovery is reserved for the protected maintenance worker.
	PhaseRecovery ResultPhase = "recovery"
)

// ResultHandoff comes from a trusted job dependency. The operation and phase
// come from the caller's plan independently of the producer's upload outputs.
type ResultHandoff struct {
	ArtifactID    int64       `json:"artifact_id"`
	PayloadDigest string      `json:"payload_digest"`
	OperationID   string      `json:"operation_id"`
	Phase         ResultPhase `json:"phase"`
	RunID         int64       `json:"run_id"`
	RunAttempt    int         `json:"run_attempt"`
}

func (h ResultHandoff) validate() error {
	if h.ArtifactID <= 0 || h.RunID <= 0 || h.RunAttempt <= 0 || !operation.ValidIdentifier(h.OperationID) ||
		!operation.ValidPayloadDigest(h.PayloadDigest) || h.Phase.kind() == "" {
		return fmt.Errorf("%w: invalid trusted job handoff", ErrArtifactBinding)
	}

	return nil
}

func (p ResultPhase) kind() operation.Kind {
	switch p {
	case PhaseScan:
		return operation.KindScan
	case PhaseClassify:
		return operation.KindClassify
	case PhaseRepair, PhaseStage:
		return operation.KindRepair
	case PhaseEffect:
		return operation.KindApply
	case PhaseDecision:
		return operation.KindDecision
	case PhaseMeasure:
		return operation.KindMeasure
	default:
		return ""
	}
}

func (p ResultPhase) permits(workflow string) bool {
	switch workflow {
	case operation.MonitorWorkflow:
		return p == PhaseScan || p == PhaseClassify || p == PhaseRepair || p == PhaseStage || p == PhaseEffect
	case "decision.yml":
		return p == PhaseDecision || p == PhaseEffect || p == PhaseRepair || p == PhaseStage
	case operation.MaintenanceWorkflow:
		return p == PhaseMeasure || p == PhaseRecovery
	default:
		return false
	}
}

func (a *GitAPI) verifyDirectRun(ctx context.Context, h ResultHandoff) (ActionsRun, error) {
	run, err := a.workflowRun(ctx, h.RunID, h.RunAttempt)
	if err != nil {
		return ActionsRun{}, err
	}

	if run.ID != h.RunID || run.Attempt != h.RunAttempt || run.Path != ".github/workflows/"+run.Workflow ||
		!h.Phase.permits(run.Workflow) || run.HeadRepository != a.repository || run.HeadBranch != "gha" ||
		run.Actor == "" || run.ActorID <= 0 || run.TriggeringActor == "" || run.TriggeringActorID <= 0 {
		return ActionsRun{}, fmt.Errorf("%w: untrusted producer workflow coordinates", ErrArtifactBinding)
	}

	if !validCommitSHA(run.HeadSHA) || (run.Event != "workflow_dispatch" && (run.Event != "schedule" || run.Workflow == "decision.yml")) {
		return ActionsRun{}, fmt.Errorf("%w: producer event %q", ErrArtifactBinding, run.Event)
	}

	if run.Workflow == "decision.yml" && (!operatorDispatcher(run) ||
		run.TriggeringActor != operation.OperatorBot || run.TriggeringActorID != run.ActorID) {
		return ActionsRun{}, fmt.Errorf("%w: decision caller must be the operator App", ErrArtifactBinding)
	}

	if err := a.verifyReachableHead(ctx, run.HeadSHA, nil); err != nil {
		return ActionsRun{}, err
	}

	if run.Attempt > 1 {
		// The attempt endpoint reports the rerun's creation time. The run
		// endpoint retains the original creation time across all attempts.
		original, err := a.workflowRun(ctx, h.RunID, 0)
		if err != nil {
			return ActionsRun{}, err
		}
		if original.ID != run.ID || original.HeadSHA != run.HeadSHA || original.Path != run.Path {
			return ActionsRun{}, fmt.Errorf("%w: original workflow run differs from the producing attempt", ErrArtifactBinding)
		}
		run.CreatedAt = original.CreatedAt
	}

	return run, nil
}

// operatorDispatcher identifies the App that submitted the original request.
func operatorDispatcher(run ActionsRun) bool {
	return run.Event == "workflow_dispatch" && run.Actor == operation.OperatorBot && run.ActorID == 363122711
}

func (a *GitAPI) directArtifact(ctx context.Context, h ResultHandoff) ([]byte, error) {
	var artifact actionsArtifact

	path := fmt.Sprintf("%s%d", a.repoPath("/actions/artifacts/"), h.ArtifactID)
	if err := a.do(ctx, http.MethodGet, path, nil, &artifact); err != nil {
		return nil, err
	}

	if artifact.ID != h.ArtifactID || artifact.WorkflowRun.ID != h.RunID || artifact.Expired {
		return nil, fmt.Errorf("%w: artifact is expired or does not belong to the trusted run", ErrArtifactBinding)
	}

	return a.downloadBoundedArtifact(ctx, h.ArtifactID, h.Phase.artifactLimit())
}

func bindDirectEnvelope(event operation.Envelope, h ResultHandoff, run ActionsRun) (operation.Envelope, error) {
	producer := operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}
	if event.Run == nil || !sameRun(*event.Run, producer) || event.RecordedBy != nil || event.OperationID != h.OperationID ||
		event.Kind != h.Phase.kind() || (event.Staging != nil) != (h.Phase == PhaseStage) || !event.Status.Terminal() {
		return operation.Envelope{}, fmt.Errorf("%w: result differs from the expected operation, phase or producing attempt", ErrArtifactBinding)
	}

	switch h.Phase {
	case PhaseScan, PhaseMeasure:
		if expected := fmt.Sprintf("op-%s-%d", event.Kind, run.ID); event.OperationID != expected {
			return operation.Envelope{}, fmt.Errorf("%w: unstable scan or measurement operation identity", ErrArtifactBinding)
		}

		event.Actor = run.TriggeringActor
		if h.Phase == PhaseScan && event.RequestID != "" {
			if !operatorDispatcher(run) {
				return operation.Envelope{}, fmt.Errorf("%w: scan request identity requires an operator dispatch", ErrArtifactBinding)
			}

			event.Actor = operation.OperatorActor
		}
	case PhaseDecision:
		if event.Actor != operation.OperatorActor {
			return operation.Envelope{}, fmt.Errorf("%w: decision requires the configured human actor", ErrArtifactBinding)
		}
	case PhaseEffect:
		event.Actor = operation.AutomaticRepairActor
		if run.Workflow == "decision.yml" {
			event.Actor = operation.OperatorActor
		}
	case PhaseClassify:
		event.Actor = operation.AutomaticRepairActor
	default:
		event.Actor = run.TriggeringActor
	}

	return event, nil
}

func (p ResultPhase) artifactLimit() int64 {
	switch p {
	case PhaseScan:
		return operation.MaxScanResultBytes + 1<<20
	case PhaseRepair:
		return maxDirectArtifactBytes
	default:
		return maxEnvelopeArtifactBytes
	}
}
