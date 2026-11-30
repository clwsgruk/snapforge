package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errInvalidRepairReservation = errors.New("repair dispatch has no matching published reservation")

func admitRepair(ctx context.Context, request repairCommandRequest, requestPath, revisionPatch string, now time.Time) error {
	if request.BaseSHA != "" || request.FailedHeadSHA != "" || request.WorkflowPath != "" {
		return errInvalidRepairReservation
	}

	token := os.Getenv("SNAPFORGE_ADMISSION_TOKEN")

	client, err := github.NewWithToken(github.Options{AuthToken: token})
	if err != nil {
		return err
	}

	source := branch.NewSource(branch.ClientProviderFunc(func(context.Context) (branch.Client, error) {
		return client, nil
	}), branch.SourceOptions{Repository: request.Run.Repository, StateRef: "refs/heads/data", SnapshotPath: "dashboard.json"})

	view, err := source.Current(ctx)
	if err != nil || !view.Trusted || view.Stale {
		return fmt.Errorf("verify published repair reservation: %w", errors.Join(errInvalidRepairReservation, err))
	}

	if !hasPendingRepair(view, request) {
		return errInvalidRepairReservation
	}

	if err := verifyRepairGuidance(ctx, client, request, view.DataSHA); err != nil {
		return err
	}

	if err := bindRepairFinding(&request, view); err != nil {
		return err
	}

	if request.RequestID == "" && (request.OperationID != operation.AutomaticRepairID(request.Finding.Repository, request.Finding.ID) ||
		!hasCurrentRepairCoverage(view, request.Finding)) {
		return errInvalidRepairReservation
	}

	if request.RepairIteration > 0 {
		if err := downloadRevisionPatch(ctx, client, &request, view, revisionPatch, token, now); err != nil {
			return err
		}
	} else {
		if err := bindRepairObservation(&request, view); err != nil {
			return err
		}

		request.BaseSHA, err = resolveRepairBase(ctx, request.Finding.Repository)
		if err != nil {
			return err
		}
	}

	data, err := json.Marshal(request)
	if err != nil {
		return err
	}

	return writeWorkerFile(requestPath, data)
}

func hasCurrentRepairCoverage(view branch.View, finding harness.Finding) bool {
	parts := strings.SplitN(finding.ObservationRef, ":", 4)
	if view.LastScan == nil || len(parts) != 4 || parts[0] != "scan" || parts[1] != view.LastScan.ID || parts[3] != finding.Repository {
		return false
	}

	return snapshot.HasCurrentRepairCoverage(view.LastScan, view.Coverage, finding)
}

func hasPendingRepair(view branch.View, request repairCommandRequest) bool {
	return slices.ContainsFunc(view.Operations, func(item branch.Operation) bool {
		return item.ID == request.OperationID && item.Kind == operation.KindRepair && item.Status == operation.StatusPending &&
			item.Subject == request.subject() && item.Lineage == request.Lineage && item.RequestID == request.RequestID &&
			item.Budget != nil && item.Budget.UsedIterations == request.RepairIteration
	})
}

func bindRepairFinding(request *repairCommandRequest, view branch.View) error {
	finding := slices.IndexFunc(view.Findings, func(item harness.Finding) bool {
		return item.ID == request.Finding.ID && item.Repository == request.Finding.Repository && item.Status == harness.FindingOpen
	})
	if finding < 0 {
		return errInvalidRepairReservation
	}

	request.Finding = view.Findings[finding]

	var best *harness.Classification

	for index := range view.ClassificationHistory {
		item := &view.ClassificationHistory[index]
		if item.FindingID == request.Finding.ID && item.Repository == request.Finding.Repository &&
			(best == nil || item.Revision > best.Revision || item.Revision == best.Revision && item.CreatedAt.After(best.CreatedAt)) {
			best = item
		}
	}

	if best == nil || !best.Authoritative || best.Disposition != harness.NonTransient {
		return errInvalidRepairReservation
	}

	request.Classification = *best
	request.ContextRef = request.Finding.ObservationRef

	return nil
}

func bindRepairObservation(request *repairCommandRequest, view branch.View) error {
	for _, run := range view.FailedRuns {
		if request.Finding.Kind == "failed-run" && run.Repository == request.Finding.Repository && run.ID > 0 && run.Attempt > 0 &&
			run.AttemptURL() == request.Finding.SourceURL && request.Finding.Fingerprint == "failed-run:"+run.WorkflowKind+":"+run.HeadSHA &&
			repairCommandBaseSHA.MatchString(run.HeadSHA) && operation.ValidRepairWorkflowPath(run.Path) {
			request.FailedHeadSHA, request.WorkflowPath = run.HeadSHA, run.Path

			return nil
		}
	}

	return errInvalidRepairReservation
}

func verifyRepairGuidance(ctx context.Context, client *github.Client, request repairCommandRequest, dataSHA string) error {
	if request.RequestID == "" {
		if request.Guidance != "" {
			return errInvalidRepairReservation
		}

		return nil
	}

	decisionID := "op-decision-" + request.RequestID

	data, err := client.RawContents(ctx, request.Run.Repository, "operations/"+decisionID+".json", dataSHA)
	if err != nil {
		return fmt.Errorf("read published repair decision: %w", err)
	}

	var decision struct {
		Operation struct {
			ID        string            `json:"id"`
			Kind      operation.Kind    `json:"kind"`
			Outcome   operation.Outcome `json:"outcome"`
			Subject   operation.Subject `json:"subject"`
			RequestID string            `json:"request_id"`
			Intent    struct {
				Action         string `json:"action"`
				GuidanceDigest string `json:"guidance_digest"`
			} `json:"intent"`
		} `json:"operation"`
	}
	if err := json.Unmarshal(data, &decision); err != nil {
		return fmt.Errorf("decode published repair guidance: %w", err)
	}

	item := decision.Operation
	if item.ID != decisionID || item.Kind != operation.KindDecision || item.RequestID != request.RequestID ||
		item.Subject.Repository != request.Finding.Repository || item.Subject.FindingID != request.Finding.ID {
		return errInvalidRepairReservation
	}

	if request.RepairIteration == 0 && item.Outcome == "retry-requested" && item.Intent.Action == "retry" && request.Guidance == "" {
		return nil
	}

	hash := sha256.Sum256([]byte(request.Guidance))
	if request.RepairIteration <= 0 || item.Outcome != "revision-requested" || item.Intent.Action != "revise" ||
		request.Guidance == "" || !operation.IsDiagnostic(request.Guidance) || item.Intent.GuidanceDigest != "sha256:"+hex.EncodeToString(hash[:]) {
		return errInvalidRepairReservation
	}

	return nil
}

func downloadRevisionPatch(ctx context.Context, client *github.Client, request *repairCommandRequest, view branch.View, filename, token string, now time.Time) error {
	parentID := request.Lineage.ParentOperationID
	if parentID == "" || filename == "" {
		return errInvalidRepairReservation
	}

	directory, err := os.MkdirTemp(filepath.Dir(filename), ".revision-source-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(directory) }() // Source archives are disposable after admission.

	data, err := client.RawContents(ctx, request.Run.Repository, "operations/"+parentID+".json", view.DataSHA)
	if err != nil {
		return fmt.Errorf("read pinned predecessor operation: %w", err)
	}

	parent, err := ledger.DecodeOperationRecord(data)
	if err != nil {
		return err
	}

	ref, err := predecessorRef(parent, *request, now)
	if err != nil {
		return err
	}

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, "snapforge-envelope-"+parent.TerminalEventID, directory, token); err != nil {
		return err
	}

	data, err = readWorkerFile(filepath.Join(directory, "envelope.json"), operation.MaxEnvelopeBytes)
	if err != nil {
		return err
	}

	previous, err := operation.Decode(data)
	if err != nil {
		return err
	}

	if previous.EventID != parent.TerminalEventID || previous.OperationID != parentID || previous.Subject != request.subject() ||
		previous.Run == nil || previous.Run.Repository != request.Run.Repository || previous.RepairIteration != request.RepairIteration || !slices.Contains(previous.Evidence, ref) {
		return errInvalidRepairReservation
	}

	if err := downloadRepairArtifact(ctx, request.Run.Repository, ref.RunID, ref.Name, directory, token); err != nil {
		return err
	}

	manifest, patch, err := remediation.VerifyRepairCandidateBundle(filepath.Join(directory, "candidate.zip"), previous)
	if err != nil {
		return err
	}

	if manifest.FailedHeadSHA == "" || manifest.WorkflowPath == "" {
		return errInvalidRepairReservation
	}

	request.BaseSHA, request.FailedHeadSHA, request.WorkflowPath = manifest.BaseSHA, manifest.FailedHeadSHA, manifest.WorkflowPath

	return writeWorkerFile(filename, patch)
}

func predecessorRef(parent ledger.OperationRecord, request repairCommandRequest, now time.Time) (operation.EvidenceRef, error) {
	item := parent.Operation
	if item.ID != request.Lineage.ParentOperationID || item.Subject != request.subject() || item.Kind != operation.KindRepair ||
		item.Status != operation.StatusSucceeded || item.Outcome != operation.OutcomeValidated ||
		item.Budget == nil || item.Budget.UsedIterations != request.RepairIteration || !repairCommandIdentifier.MatchString(parent.TerminalEventID) {
		return operation.EvidenceRef{}, errInvalidRepairReservation
	}

	index := slices.IndexFunc(item.Evidence, func(ref operation.EvidenceRef) bool {
		return ref.Kind == "repair-candidate" && ref.ExpiresAt.After(now) && ref.Validate() == nil
	})
	if index < 0 {
		return operation.EvidenceRef{}, errInvalidRepairReservation
	}

	return item.Evidence[index], nil
}

func downloadRepairArtifact(ctx context.Context, repository string, runID int64, name, directory, token string) error {
	command := exec.CommandContext(ctx, "gh", "run", "download", strconv.FormatInt(runID, 10), "--repo", repository, "--name", name, "--dir", directory)

	command.Env = append(agent.GitEnvironment(), "GH_TOKEN="+token)
	if err := command.Run(); err != nil {
		return fmt.Errorf("download the bound repair artifact: %w", err)
	}

	return nil
}
