package repair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// AdmitWorker verifies the reservation and replaces the private request with admitted evidence.
func AdmitWorker(ctx context.Context, request Request, requestPath, revisionPatch, token string, now time.Time) error {
	if request.BaseSHA != "" || request.FailedHeadSHA != "" || request.WorkflowPath != "" {
		return ErrInvalidReservation
	}

	client, err := github.NewWithToken(github.Options{AuthToken: token})
	if err != nil {
		return err
	}

	revision, err := readAdmittedRevision(ctx, client, request.Run.Repository)
	if err != nil {
		return err
	}

	binding := AdmissionBinding{
		OperationID: request.OperationID, Subject: request.subject(), Lineage: request.Lineage,
		RequestID: request.RequestID, RepairIteration: request.RepairIteration,
	}

	return writeAdmittedRepair(ctx, client, revision, binding, request, requestPath, revisionPatch, token, now)
}

// AdmitClaim builds a private request from the signed data branch for the
// current monitor or decision run. Dispatch inputs supply only the ID and
// optional guidance already authenticated by the committed decision.
func AdmitClaim(ctx context.Context, run operation.Run, id, guidance, requestPath, revisionPatch, token string, now time.Time) error {
	if !operation.ValidIdentifier(id) || !isInlineRepair(run.Workflow) {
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

	return writeAdmittedRepair(ctx, client, revision, binding, request, requestPath, revisionPatch, token, now)
}

func readAdmittedRevision(ctx context.Context, client databranch.Client, repository string) (databranch.Revision, error) {
	reader := databranch.Reader{Repository: repository}

	revision, err := reader.Current(ctx, client)
	if err != nil || !revision.Trusted {
		return databranch.Revision{}, fmt.Errorf("verify published repair reservation: %w", errors.Join(ErrInvalidReservation, err))
	}

	return revision, nil
}

func claimedRepairRequest(dashboard snapshot.Dashboard, run operation.Run, id, guidance string) (Request, AdmissionBinding, error) {
	index := slices.IndexFunc(dashboard.Operations, func(item snapshot.Operation) bool { return item.ID == id })
	if index < 0 {
		return Request{}, AdmissionBinding{}, ErrInvalidReservation
	}

	claim := dashboard.Operations[index]
	// A later attempt can replay the publisher or staging job from the original
	// evidence. Only a fresh claim can authorize another agent invocation.
	if claim.Owner == nil || claim.Owner.Ref != "refs/heads/gha" || !claim.Owner.Owns(run) ||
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

func writeAdmittedRepair(ctx context.Context, client *github.Client, revision databranch.Revision, binding AdmissionBinding, request Request, requestPath, revisionPatch, token string, now time.Time) error {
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

	if request.RepairIteration > 0 {
		if err := downloadRevisionPatch(ctx, client, binding, &request, revision.SHA, revisionPatch, token, now); err != nil {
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
		return binding.ValidateGuidance(snapshot.Operation{}, guidance)
	}

	decisionID, err := operation.IDForRequest(operation.KindDecision, binding.RequestID)
	if err != nil {
		return ErrInvalidReservation
	}

	data, err := client.RawContents(ctx, repository, "operations/"+decisionID+".json", dataSHA)
	if err != nil {
		return fmt.Errorf("read published repair decision: %w", err)
	}

	var decision struct {
		Operation snapshot.Operation `json:"operation"`
	}
	if err := json.Unmarshal(data, &decision); err != nil {
		return fmt.Errorf("decode published repair guidance: %w", err)
	}

	return binding.ValidateGuidance(decision.Operation, guidance)
}

func downloadRevisionPatch(ctx context.Context, client *github.Client, binding AdmissionBinding, request *Request, dataSHA, filename, token string, now time.Time) error {
	parentID := request.Lineage.ParentOperationID
	if parentID == "" || filename == "" {
		return ErrInvalidReservation
	}

	data, err := client.RawContents(ctx, request.Run.Repository, "operations/"+parentID+".json", dataSHA)
	if err != nil {
		return fmt.Errorf("read pinned predecessor operation: %w", err)
	}

	parent, err := ledger.DecodeOperationRecord(data)
	if err != nil {
		return err
	}

	ref, err := binding.RevisionEvidence(parent.Operation, parent.TerminalEventID, now)
	if err != nil {
		return err
	}

	if parent.Operation.Owner != nil {
		return durableRevisionPatch(ctx, client, binding, request, dataSHA, filename, parent, ref)
	}

	return legacyRevisionPatch(ctx, binding, request, filename, token, parent.TerminalEventID, ref)
}

func legacyRevisionPatch(ctx context.Context, binding AdmissionBinding, request *Request, filename string, token string, terminalEventID string, ref operation.EvidenceRef) error {
	directory, err := os.MkdirTemp(filepath.Dir(filename), ".revision-source-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(directory) }() // Source archives are disposable after admission.

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, "snapforge-envelope-"+terminalEventID, directory, token); err != nil {
		return err
	}

	data, err := workerprocess.ReadFile(filepath.Join(directory, "envelope.json"), operation.MaxEnvelopeBytes)
	if err != nil {
		return err
	}

	previous, err := operation.Decode(data)
	if err != nil {
		return err
	}

	if !binding.MatchesRevisionEnvelope(previous, request.Run.Repository, terminalEventID, ref) {
		return ErrInvalidReservation
	}

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, ref.Name, directory, token); err != nil {
		return err
	}

	manifest, patch, err := VerifyRepairCandidateBundle(filepath.Join(directory, "candidate.zip"), previous)
	if err != nil {
		return err
	}

	return writeRevisionPatch(request, filename, manifest, patch)
}

func downloadRepairArtifact(ctx context.Context, repository string, runID int64, name, directory, token string) error {
	command := exec.CommandContext(ctx, "gh", "run", "download", strconv.FormatInt(runID, 10), "--repo", repository, "--name", name, "--dir", directory)

	command.Env = append(agent.GitEnvironment(), "GH_TOKEN="+token)
	if err := command.Run(); err != nil {
		return fmt.Errorf("download the bound repair artifact: %w", err)
	}

	return nil
}
