package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func admitRepair(ctx context.Context, request repairCommandRequest, requestPath, revisionPatch string, now time.Time) error {
	if request.BaseSHA != "" || request.FailedHeadSHA != "" || request.WorkflowPath != "" {
		return repair.ErrInvalidReservation
	}

	token := os.Getenv("SNAPFORGE_ADMISSION_TOKEN")

	client, err := github.NewWithToken(github.Options{AuthToken: token})
	if err != nil {
		return err
	}

	reader := databranch.Reader{Repository: request.Run.Repository}

	revision, err := reader.Current(ctx, client)
	if err != nil || !revision.Trusted {
		return fmt.Errorf("verify published repair reservation: %w", errors.Join(repair.ErrInvalidReservation, err))
	}

	binding := repair.AdmissionBinding{
		OperationID: request.OperationID, Subject: request.subject(), Lineage: request.Lineage,
		RequestID: request.RequestID, RepairIteration: request.RepairIteration,
	}

	if !binding.Pending(revision.Dashboard) {
		return repair.ErrInvalidReservation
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

	data, err := json.Marshal(request)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(requestPath, data)
}

func verifyRepairGuidance(ctx context.Context, client *github.Client, binding repair.AdmissionBinding, repository, dataSHA, guidance string) error {
	if binding.RequestID == "" {
		return binding.ValidateGuidance(snapshot.Operation{}, guidance)
	}

	decisionID, err := operation.IDForRequest(operation.KindDecision, binding.RequestID)
	if err != nil {
		return repair.ErrInvalidReservation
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

func downloadRevisionPatch(ctx context.Context, client *github.Client, binding repair.AdmissionBinding, request *repairCommandRequest, dataSHA, filename, token string, now time.Time) error {
	parentID := request.Lineage.ParentOperationID
	if parentID == "" || filename == "" {
		return repair.ErrInvalidReservation
	}

	directory, err := os.MkdirTemp(filepath.Dir(filename), ".revision-source-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(directory) }() // Source archives are disposable after admission.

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

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, "snapforge-envelope-"+parent.TerminalEventID, directory, token); err != nil {
		return err
	}

	data, err = workerprocess.ReadFile(filepath.Join(directory, "envelope.json"), operation.MaxEnvelopeBytes)
	if err != nil {
		return err
	}

	previous, err := operation.Decode(data)
	if err != nil {
		return err
	}

	if !binding.MatchesRevisionEnvelope(previous, request.Run.Repository, parent.TerminalEventID, ref) {
		return repair.ErrInvalidReservation
	}

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, ref.Name, directory, token); err != nil {
		return err
	}

	manifest, patch, err := repair.VerifyRepairCandidateBundle(filepath.Join(directory, "candidate.zip"), previous)
	if err != nil {
		return err
	}

	if manifest.FailedHeadSHA == "" || manifest.WorkflowPath == "" {
		return repair.ErrInvalidReservation
	}

	request.BaseSHA, request.FailedHeadSHA, request.WorkflowPath = manifest.BaseSHA, manifest.FailedHeadSHA, manifest.WorkflowPath

	return workerprocess.WriteFile(filename, patch)
}

func downloadRepairArtifact(ctx context.Context, repository string, runID int64, name, directory, token string) error {
	command := exec.CommandContext(ctx, "gh", "run", "download", strconv.FormatInt(runID, 10), "--repo", repository, "--name", name, "--dir", directory)

	command.Env = append(agent.GitEnvironment(), "GH_TOKEN="+token)
	if err := command.Run(); err != nil {
		return fmt.Errorf("download the bound repair artifact: %w", err)
	}

	return nil
}
