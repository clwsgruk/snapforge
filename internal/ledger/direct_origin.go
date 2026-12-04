package ledger

import (
	"context"
	"fmt"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func phasePermits(p databranch.ResultPhase, workflow string) bool {
	switch workflow {
	case operation.MonitorWorkflow:
		return p == databranch.PhaseScan || p == databranch.PhaseClassify || p == databranch.PhaseRepair || p == databranch.PhaseStage || p == databranch.PhaseEffect
	case "decision.yml":
		return p == databranch.PhaseDecision || p == databranch.PhaseEffect || p == databranch.PhaseRepair || p == databranch.PhaseStage
	case operation.MaintenanceWorkflow:
		return p == databranch.PhaseMeasure || p == databranch.PhaseRecovery
	default:
		return false
	}
}

func (a *GitAPI) verifyDirectRun(ctx context.Context, h databranch.ResultHandoff) (ActionsRun, error) {
	run, err := a.workflowRun(ctx, h.RunID, h.RunAttempt)
	if err != nil {
		return ActionsRun{}, err
	}

	if run.ID != h.RunID || run.Attempt != h.RunAttempt || run.Path != ".github/workflows/"+run.Workflow ||
		!phasePermits(h.Phase, run.Workflow) || run.HeadRepository != a.repository || run.HeadBranch != operation.ControllerBranch ||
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

	if err := a.verifyReachableHead(ctx, run.HeadSHA); err != nil {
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

func (a *GitAPI) directArtifact(ctx context.Context, h databranch.ResultHandoff) ([]byte, error) {
	var artifact actionsArtifact

	path := fmt.Sprintf("%s%d", a.repoPath("/actions/artifacts/"), h.ArtifactID)
	if err := a.do(ctx, http.MethodGet, path, nil, &artifact); err != nil {
		return nil, err
	}

	if artifact.ID != h.ArtifactID || artifact.WorkflowRun.ID != h.RunID || artifact.Expired {
		return nil, fmt.Errorf("%w: artifact is expired or does not belong to the trusted run", ErrArtifactBinding)
	}

	return a.downloadBoundedArtifact(ctx, h.ArtifactID, artifactLimit(h.Phase))
}

func bindDirectEnvelope(event operation.Envelope, h databranch.ResultHandoff, run ActionsRun) (operation.Envelope, error) {
	producer := operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}
	if event.Run == nil || !sameRun(*event.Run, producer) || event.RecordedBy != nil || event.OperationID != h.OperationID ||
		event.Kind != h.Phase.Kind() || (event.Staging != nil) != (h.Phase == databranch.PhaseStage) || !event.Status.Terminal() {
		return operation.Envelope{}, fmt.Errorf("%w: result differs from the expected operation, phase or producing attempt", ErrArtifactBinding)
	}

	switch h.Phase {
	case databranch.PhaseScan, databranch.PhaseMeasure:
		if expected := fmt.Sprintf("op-%s-%d", event.Kind, run.ID); event.OperationID != expected {
			return operation.Envelope{}, fmt.Errorf("%w: unstable scan or measurement operation identity", ErrArtifactBinding)
		}

		event.Actor = run.TriggeringActor
		if h.Phase == databranch.PhaseScan && event.RequestID != "" {
			if !operatorDispatcher(run) {
				return operation.Envelope{}, fmt.Errorf("%w: scan request identity requires an operator dispatch", ErrArtifactBinding)
			}

			event.Actor = operation.OperatorActor
		}
	case databranch.PhaseDecision:
		if event.Actor != operation.OperatorActor {
			return operation.Envelope{}, fmt.Errorf("%w: decision requires the configured human actor", ErrArtifactBinding)
		}
	case databranch.PhaseEffect:
		event.Actor = operation.AutomaticRepairActor
		if run.Workflow == "decision.yml" {
			event.Actor = operation.OperatorActor
		}
	case databranch.PhaseClassify:
		event.Actor = operation.AutomaticRepairActor
	default:
		event.Actor = run.TriggeringActor
	}

	return event, nil
}

func artifactLimit(p databranch.ResultPhase) int64 {
	switch p {
	case databranch.PhaseScan:
		return operation.MaxScanResultBytes + 1<<20
	case databranch.PhaseClassify:
		return operation.MaxEnvelopeBytes + operation.MaxPublicPromptBytes*operation.MaxPublicEvidenceFiles + 1<<20
	case databranch.PhaseRepair:
		return maxDirectArtifactBytes
	default:
		return maxEnvelopeArtifactBytes
	}
}
