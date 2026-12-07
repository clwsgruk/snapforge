package repair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// AdmitClaim builds a private request from the signed data branch for the
// current monitor or decision run. Dispatch inputs supply only the ID and
// optional guidance already authenticated by the committed decision.
func AdmitClaim(ctx context.Context, run operation.Run, id, guidance, requestPath, revisionPatch, token string, now time.Time) error {
	if !operation.ValidIdentifier(id) || !operation.RepairProducer(run.Workflow) {
		return ErrInvalidReservation
	}

	client, err := github.NewWithToken(github.Options{AuthToken: token})
	if err != nil {
		return err
	}

	revision, err := readAdmittedRevision(ctx, client, run.Repository)
	if err != nil {
		return err
	}

	request, binding, err := claimedRepairRequest(revision.Dashboard, run, id, guidance)
	if err != nil {
		return err
	}

	return writeAdmittedRepair(ctx, client, revision, binding, request, requestPath, revisionPatch, now)
}

func readAdmittedRevision(ctx context.Context, client databranch.Client, repository string) (databranch.Revision, error) {
	reader := databranch.Reader{Repository: repository}

	revision, err := reader.Current(ctx, client)
	if err != nil || !revision.Trusted {
		return databranch.Revision{}, fmt.Errorf("verify published repair reservation: %w", errors.Join(ErrInvalidReservation, err))
	}

	return revision, nil
}

func claimedRepairRequest(dashboard databranch.Dashboard, run operation.Run, id, guidance string) (Request, AdmissionBinding, error) {
	index := slices.IndexFunc(dashboard.Operations, func(item databranch.Operation) bool { return item.ID == id })
	if index < 0 {
		return Request{}, AdmissionBinding{}, ErrInvalidReservation
	}

	claim := dashboard.Operations[index]
	// A later attempt can replay the publisher or staging job from the original
	// evidence. Only a fresh claim can authorize another agent invocation.
	if !claim.Owner.Authorizes(run) ||
		claim.Owner.Run.Attempt != run.Attempt || claim.Kind != operation.KindRepair || claim.Status != operation.StatusPending || claim.Budget == nil || claim.RepairObservation == nil {
		return Request{}, AdmissionBinding{}, ErrInvalidReservation
	}

	binding := AdmissionBinding{
		OperationID: claim.ID, Subject: claim.Subject, Lineage: claim.Lineage,
		RequestID: claim.RequestID, RepairIteration: claim.Budget.UsedIterations,
		observation: claim.RepairObservation,
	}
	request := Request{
		SchemaVersion: RequestSchemaVersion, OperationID: claim.ID, Run: run,
		RepairIteration: binding.RepairIteration, Finding: observation.Finding{ID: claim.Subject.FindingID, Repository: claim.Subject.Repository},
		Lineage: claim.Lineage, RequestID: claim.RequestID, Guidance: guidance,
	}

	return request, binding, request.validate()
}

func writeAdmittedRepair(ctx context.Context, client *github.Client, revision databranch.Revision, binding AdmissionBinding, request Request, requestPath, revisionPatch string, now time.Time) error {
	if !binding.Pending(revision.Dashboard) {
		return ErrInvalidReservation
	}

	if err := verifyRepairGuidance(ctx, client, binding, request.Run.Repository, revision.SHA, request.Guidance); err != nil {
		return err
	}

	evidence, err := binding.Evidence(revision.Dashboard)
	if err != nil {
		return err
	}

	request.Finding, request.Classification = evidence.Finding, evidence.Classification
	request.ContextRef = evidence.Finding.ObservationRef

	if err := addClassifierDiagnosis(ctx, client, revision, &request); err != nil {
		return err
	}

	if request.RepairIteration > 0 {
		if err := downloadRevisionPatch(ctx, client, binding, &request, revision.SHA, revisionPatch, now); err != nil {
			return err
		}
	} else {
		request.FailedHeadSHA, request.WorkflowPath = evidence.FailedHeadSHA, evidence.WorkflowPath

		request.BaseSHA, err = resolveRepairBase(ctx, request.Finding.Repository)
		if err != nil {
			return err
		}
	}

	if err := request.validate(); err != nil {
		return err
	}

	data, err := json.Marshal(request)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(requestPath, data)
}

func verifyRepairGuidance(ctx context.Context, client *github.Client, binding AdmissionBinding, repository, dataSHA, guidance string) error {
	if binding.RequestID == "" {
		return binding.ValidateGuidance(databranch.Operation{}, guidance)
	}

	decisionID, err := operation.IDForRequest(operation.KindDecision, binding.RequestID)
	if err != nil {
		return ErrInvalidReservation
	}

	decision, err := (databranch.Reader{Repository: repository}).OperationAt(ctx, client, dataSHA, decisionID)
	if err != nil {
		return fmt.Errorf("read published repair decision: %w", err)
	}

	return binding.ValidateGuidance(decision.Operation, guidance)
}

func downloadRevisionPatch(ctx context.Context, client *github.Client, binding AdmissionBinding, request *Request, dataSHA, filename string, now time.Time) error {
	parentID := request.Lineage.ParentOperationID
	if parentID == "" || filename == "" {
		return ErrInvalidReservation
	}

	parent, err := (databranch.Reader{Repository: request.Run.Repository}).OperationAt(ctx, client, dataSHA, parentID)
	if err != nil {
		return fmt.Errorf("read pinned predecessor operation: %w", err)
	}

	ref, err := binding.RevisionEvidence(parent.Operation, parent.TerminalEventID, now)
	if err != nil {
		return err
	}

	return durableRevisionPatch(ctx, client, binding, request, dataSHA, filename, parent, ref)
}
