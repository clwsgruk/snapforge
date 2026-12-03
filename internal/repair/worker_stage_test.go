package repair

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	actions "github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

type stagedRepairFixture struct {
	archive    string
	candidate  operation.RepairCandidate
	validation operation.Envelope
	record     databranch.OperationRecord
	audit      databranch.AuditRecord
	state      ledger.State
	now        time.Time
}

func buildStagedRepairFixture(t *testing.T) stagedRepairFixture {
	t.Helper()

	return buildStagedRepairWorkflowFixture(t, "repair.yml")
}

func buildStagedRepairWorkflowFixture(t *testing.T, workflow string) stagedRepairFixture {
	t.Helper()

	const repository, findingID, opID = "snapcrafters/example", "finding-one", "repair-one"

	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: workflow, ID: 101, Attempt: 2}
	now := time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)
	patch := []byte("complete verified patch\n")
	log := []byte("passed")

	members := map[string][]byte{operation.RepairCandidatePatchPath: patch}

	manifest := operation.RepairCandidate{
		SchemaVersion: operation.RepairCandidateSchemaVersion, OperationID: opID, Run: run,
		RepairIteration: 1, Repository: repository, FindingID: findingID, BaseSHA: strings.Repeat("a", 40),
		TreeSHA: strings.Repeat("b", 40), PatchDigest: digestStageFixture(patch), SnapDigest: digestStageFixture(log),
		PRTitle: "fix: restore packaging", Summary: "Restore the package build",
		Agent:   operation.RepairAgentStats{Model: "fixture"},
		Commits: []operation.RepairCommit{{Subject: "fix: restore packaging", Body: "Repair the package build.", Paths: []string{"snap/snapcraft.yaml"}}},
	}

	for _, name := range operation.RequiredRepairValidators() {
		logPath := "evidence/" + name + ".log"
		members[logPath] = log
		manifest.Validators = append(manifest.Validators, operation.RepairValidatorEvidence{
			ValidatorID: name, Status: "passed", Architecture: "amd64",
			Commands: []operation.RepairCommandEvidence{{Name: "check package", LogPath: logPath, LogDigest: manifest.SnapDigest}},
		})
	}

	encoded, err := manifest.Encode()
	if err != nil {
		t.Fatalf("encode candidate manifest: %v", err)
	}

	members[operation.RepairCandidateManifestPath] = encoded

	var archive bytes.Buffer

	writer := zip.NewWriter(&archive)
	for name, data := range members {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create candidate ZIP member: %v", err)
		}

		if _, err := member.Write(data); err != nil {
			t.Fatalf("write candidate ZIP member: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("finish candidate ZIP: %v", err)
	}

	archivePath := filepath.Join(t.TempDir(), "candidate.zip")
	if err := os.WriteFile(archivePath, archive.Bytes(), 0o600); err != nil {
		t.Fatalf("write candidate ZIP fixture: %v", err)
	}

	expiresAt := now.Add(time.Hour)
	if isInlineRepair(workflow) {
		expiresAt = now.Add(60 * 24 * time.Hour)
	}

	validation := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-validation", OperationID: opID,
		Kind: operation.KindRepair, Run: &run, RepairIteration: 1, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeValidated, OccurredAt: now.Add(-time.Minute),
		Subject: operation.Subject{Repository: repository, FindingID: findingID}, Actor: "github-actions[bot]",
		Evidence: []operation.EvidenceRef{
			{
				Kind: "repair-candidate", Name: "candidate", Digest: digestStageFixture(archive.Bytes()),
				RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: expiresAt, Redacted: true,
			},
		},
	}
	dashboard := ledger.EmptyDashboard("test", now.Add(-time.Hour))
	dashboard.Findings = []observation.Finding{{ID: findingID, Repository: repository, Status: observation.FindingOpen}}
	dashboard.Classifications = []observation.Classification{{
		ID: "defect", FindingID: findingID, Repository: repository, Disposition: observation.NonTransient, Authoritative: true, Summary: "Source defect",
	}}
	base := ledger.NewState(ledger.Head{}, dashboard)

	change, err := ledger.Apply(base, []operation.Envelope{validation}, ledger.Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("publish fixture validation: %v", err)
	}

	state := ledger.NewState(ledger.Head{}, change.Dashboard)
	fixture := stagedRepairFixture{archive: archivePath, candidate: manifest, validation: validation, state: state, now: now}

	for _, item := range change.Records {
		switch item.Path {
		case databranch.OperationPath(validation.OperationID):
			fixture.record, err = databranch.DecodeOperationRecord(item.Content)
		case databranch.EventPath(validation.EventID):
			fixture.audit, err = databranch.DecodeAuditRecord(item.Content)
		}

		if err != nil {
			t.Fatalf("decode published fixture record: %v", err)
		}
	}

	fixture.state.Operations[validation.OperationID] = fixture.record
	fixture.state.Events[validation.EventID] = fixture.audit
	fixture.validation.Actor = "" // The job artifact omits the publisher's API-derived actor.

	return fixture
}

func digestStageFixture(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

type stagingRecorder struct {
	inputs []StageInput
}

func (sr *stagingRecorder) Stage(ctx context.Context, input StageInput) (StageResult, error) {
	sr.inputs = append(sr.inputs, input)

	if input.BeforeWrite != nil {
		if err := input.BeforeWrite(ctx); err != nil {
			return StageResult{}, err
		}
	}

	return StageResult{
		Repository: "clwsgruk/example", Branch: "maintenance/finding-one-0123456789abcdef", CommitSHA: strings.Repeat("c", 40),
	}, nil
}

func TestTrustedStagingProjectsOnlyMatchedApproval(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)

	for _, writable := range []bool{false, true} {
		stager := &stagingRecorder{}

		stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, fixture.validation, stageOptions{attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: writable, now: fixture.now})
		if err != nil {
			t.Fatalf("execute trusted stage: %v", err)
		}

		projected, err := ledger.Apply(fixture.state, []operation.Envelope{stage}, ledger.Options{Now: func() time.Time { return fixture.now }})
		if err != nil {
			t.Fatalf("publish stage: %v", err)
		}

		dashboard := projected.Dashboard
		if len(dashboard.Operations) != 1 || len(dashboard.Quarantined) != 0 {
			t.Fatalf("unexpected projection %+v", dashboard)
		}

		repair := dashboard.Operations[0]
		if repair.Outcome != operation.OutcomeValidated || len(repair.Evidence) != 1 || len(repair.Attempts) != 1 ||
			len(repair.Phases) != 2 || repair.Phases[1].Step != "staging" || stage.Staging.ValidationAttempt != 2 {
			t.Fatalf("staging replaced the validated outcome or exact evidence: %+v", repair)
		}

		if !writable {
			if stage.Outcome != operation.OutcomeSkippedNoWriteCredential || len(stager.inputs) != 0 ||
				len(dashboard.PendingActions) != 0 || len(repair.Receipts) != 0 || repair.Phases[1].Status != databranch.PhaseSkipped {
				t.Fatal("missing credential did not skip all target effects")
			}

			continue
		}

		if stage.Outcome != operation.OutcomeStaged || len(stager.inputs) != 1 ||
			stager.inputs[0].ExpectedTreeSHA != fixture.candidate.TreeSHA || len(stager.inputs[0].Commits) != 1 ||
			len(dashboard.PendingActions) != 1 || len(repair.Receipts) != 1 {
			t.Fatalf("candidate tree, commit plan, receipt or action was lost: %+v, %+v", stager.inputs, repair)
		}

		unbound := stage
		binding := *stage.Staging
		binding.CandidateDigest = "sha256:" + strings.Repeat("d", 64)
		unbound.Staging = &binding

		rejected, err := ledger.Apply(fixture.state, []operation.Envelope{unbound}, ledger.Options{Now: func() time.Time { return fixture.now }})
		if err != nil || len(rejected.Dashboard.PendingActions) != 0 || len(rejected.Dashboard.Quarantined) != 1 {
			t.Fatalf("publisher accepted an unbound staging result: %v, actions=%v", err, rejected.Dashboard.PendingActions)
		}

		action := dashboard.PendingActions[0]
		if action.Review.ValidationDigest != fixture.validation.Evidence[0].Digest ||
			action.Review.PatchDigest != fixture.candidate.PatchDigest ||
			!action.ExpiresAt.Equal(fixture.validation.Evidence[0].ExpiresAt) ||
			action.Review.StagingCommitSHA != stage.Staging.Proposal.StagingCommitSHA {
			t.Fatalf("approval does not bind validation, patch, fork commit and expiry: %+v", action)
		}

		for _, verb := range []operation.Action{operation.ActionApprove, operation.ActionRevise} {
			id, err := operation.IDForRequest(operation.KindDecision, "req-stage")
			if err != nil {
				t.Fatalf("derive decision operation ID: %v", err)
			}

			request := actions.DecisionRequest{
				OperationID: id, RequestID: "req-stage", Action: verb, Actor: operation.OperatorActor,
				SubjectID: action.ID, ExpectedBinding: action.BindingHash, OccurredAt: fixture.now,
				Run:     operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 102, Attempt: 1},
				Subject: operation.Subject{Repository: action.Repository, FindingID: action.FindingID, ActionID: action.ID, ProposalID: action.ProposalID},
				Lineage: operation.Lineage{ParentOperationID: action.OperationID},
			}

			want := operation.OutcomeApproved
			if verb == operation.ActionRevise {
				want = operation.OutcomeRevisionRequested
				request.Guidance = "Retain the prior layout"
			}

			confirmation, err := actions.Evaluate(dashboard, request)
			if err != nil || confirmation.Outcome != want {
				t.Fatalf("decision %s = %s, %v", verb, confirmation.Outcome, err)
			}
		}

		if !slices.ContainsFunc(projected.Records, func(item ledger.Record) bool {
			if item.Path != databranch.OperationPath(fixture.validation.OperationID) {
				return false
			}

			record, err := databranch.DecodeOperationRecord(item.Content)
			if err != nil {
				t.Fatalf("decode staged operation: %v", err)
			}

			replay, err := stagePublishedRepair(t.Context(), stager, record, fixture.audit, fixture.validation, stageOptions{attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: true, now: fixture.now})

			return err == nil && replay.EventID == "" && len(stager.inputs) == 1
		}) {
			t.Fatal("published successful stage was executed again")
		}
	}
}

func TestTrustedStagingRejectsUnacceptedOrMisboundValidation(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	hegel.Test(t, func(ht *hegel.T) {
		validation, audit, record := fixture.validation, fixture.audit, fixture.record
		now := fixture.now

		switch hegel.Draw(ht, hegel.Integers(0, 5)) {
		case 0:
			validation.Outcome, validation.Status = operation.OutcomeNoPatch, operation.StatusFailed
		case 1:
			audit.Entry.OperationID = "wrong-operation"
		case 2:
			audit.Accepted = false
		case 3:
			validation.Reason = "changed after publication"
		case 4:
			record.TerminalEventID = "different-accepted-event"
		case 5:
			now = now.Add(2 * time.Hour)
		}

		stager := &stagingRecorder{}

		_, err := stagePublishedRepair(t.Context(), stager, record, audit, validation, stageOptions{attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: true, now: now})
		if !errors.Is(err, errStagingPublication) || len(stager.inputs) != 0 {
			ht.Fatalf("invalid validation reached GitHub: %v %+v", err, stager.inputs)
		}
	})
}

func TestTrustedStagingRejectsCorruptArchiveBeforeEffects(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	if err := os.WriteFile(fixture.archive, []byte("bad artifact"), 0o600); err != nil {
		t.Fatalf("write corrupt archive fixture: %v", err)
	}

	stager := &stagingRecorder{}

	stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, fixture.validation, stageOptions{attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: true, now: fixture.now})
	if err != nil || stage.Outcome != operation.OutcomeWorkerError || len(stager.inputs) != 0 {
		t.Fatalf("corrupt archive reached GitHub: %s %v %+v", stage.Outcome, err, stager.inputs)
	}
}

func TestPublishedStageRechecksScopeBeforeWriting(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	stager := &stagingRecorder{}
	checks := 0
	options := stageOptions{
		attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: true, now: fixture.now,
		authorize: func(_ context.Context, expiresAt time.Time) error {
			checks++
			if !expiresAt.Equal(fixture.validation.Evidence[0].ExpiresAt) || checks > 1 {
				return ErrStagingObsolete
			}

			return nil
		},
	}

	stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, fixture.validation, options)
	if err != nil || stage.Outcome != operation.OutcomeWorkerError || stage.Staging.Proposal != nil || checks != 2 {
		t.Fatalf("staging recheck outcome=%s, err=%v, checks=%d", stage.Outcome, err, checks)
	}
}

func TestObsoleteStagedProposalCanOnlyBeRejected(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)

	stage, err := stagePublishedRepair(t.Context(), &stagingRecorder{}, fixture.record, fixture.audit, fixture.validation,
		stageOptions{attempt: 3, archive: fixture.archive, root: t.TempDir(), canWrite: true, now: fixture.now})
	if err != nil {
		t.Fatalf("stage bound fixture: %v", err)
	}

	fixture.state.Dashboard.Findings[0].Status = observation.FindingResolved
	expired := fixture.validation.Evidence[0].ExpiresAt.Add(time.Minute)

	projection, err := ledger.Apply(fixture.state, []operation.Envelope{stage}, ledger.Options{Now: func() time.Time { return expired }})
	if err != nil || len(projection.Dashboard.PendingActions) != 1 {
		t.Fatalf("publish obsolete stage for rejection: %v, actions=%v", err, projection.Dashboard.PendingActions)
	}

	dashboard := projection.Dashboard

	action := dashboard.PendingActions[0]
	for _, control := range dashboard.AllowedControls {
		if control.SubjectID == action.ID && control.Action != string(operation.ActionReject) {
			t.Fatalf("obsolete proposal exposed control %+v", control)
		}
	}

	id, err := operation.IDForRequest(operation.KindDecision, "req-obsolete")
	if err != nil {
		t.Fatalf("derive rejection operation ID: %v", err)
	}

	request := actions.DecisionRequest{
		OperationID: id, RequestID: "req-obsolete", Actor: operation.OperatorActor, Action: operation.ActionReject,
		SubjectID: action.ID, ExpectedBinding: action.BindingHash, OccurredAt: expired,
		Run:     operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 103, Attempt: 1},
		Subject: operation.Subject{Repository: action.Repository, FindingID: action.FindingID, ActionID: action.ID, ProposalID: action.ProposalID},
		Lineage: operation.Lineage{ParentOperationID: action.OperationID},
	}

	result, err := actions.Evaluate(dashboard, request)
	if err != nil || result.Outcome != operation.OutcomeRejected {
		t.Fatalf("obsolete proposal rejection=%q, err=%v", result.Outcome, err)
	}
}

type testDurableRepairFiles map[string][]byte

func (f testDurableRepairFiles) RawContents(_ context.Context, repository, path, revision string) ([]byte, error) {
	if data, exists := f[path]; exists && repository == "clwsgruk/snapforge" && revision == "0123456789abcdef0123456789abcdef01234567" {
		return data, nil
	}

	return nil, fmt.Errorf("%s: %w", path, os.ErrNotExist)
}

func TestDurableStagingUsesAcceptedBytesAfterActionsUploadExpires(t *testing.T) {
	fixture := buildStagedRepairWorkflowFixture(t, operation.MonitorWorkflow)
	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/gha"}
	run := *validation.Run
	run.Attempt++
	options := DurableStaging{Run: run, OperationID: validation.OperationID, ValidationID: validation.EventID}

	fixtureArchive, err := os.ReadFile(fixture.archive)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(fixture.archive); err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(validation)
	if err != nil {
		t.Fatal(err)
	}

	receipt, err := json.Marshal(databranch.ResultReceipt{
		SchemaVersion: databranch.RecordSchemaVersion, Accepted: true, EventID: validation.EventID, Outcome: operation.OutcomeValidated,
		Handoff: databranch.ResultHandoff{
			ArtifactID: 90, PayloadDigest: operation.PayloadDigest(payload), OperationID: validation.OperationID,
			Phase: databranch.PhaseRepair, RunID: validation.Run.ID, RunAttempt: validation.Run.Attempt,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	files := testDurableRepairFiles{
		databranch.EvidencePath(validation.OperationID, validation.EventID, "envelope.json"): payload,
		databranch.EvidencePath(validation.OperationID, validation.EventID, "candidate.zip"): fixtureArchive,
		"runs/101/attempts/2/results/repair/" + validation.OperationID + ".json":             receipt,
	}

	if !stagingClaimOwns(fixture.record, options) {
		t.Fatal("same-run stage retry was not recognized")
	}

	wrong := options

	wrong.Run.ID++
	if stagingClaimOwns(fixture.record, wrong) {
		t.Fatal("another run was allowed to stage the candidate")
	}

	read, archive, err := readDurableCandidate(t.Context(), files, run.Repository, "0123456789abcdef0123456789abcdef01234567", fixture.record)
	if err != nil || !bytes.Equal(archive, fixtureArchive) || read.Run.Attempt != 2 {
		t.Fatalf("could not read exact durable candidate: %v", err)
	}

	directory := t.TempDir()

	filename := filepath.Join(directory, "published.zip")
	if err := os.WriteFile(filename, archive, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, writable := range []bool{false, true} {
		stager := &stagingRecorder{}

		stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, read, stageOptions{
			attempt: run.Attempt, archive: filename, root: directory, canWrite: writable, now: fixture.now.Add(8 * 24 * time.Hour),
		})
		if err != nil || stage.Staging == nil || stage.Staging.ValidationAttempt != validation.Run.Attempt {
			t.Fatalf("stage binding after upload expiry = %+v, err=%v", stage, err)
		}

		if !writable {
			if stage.Outcome != operation.OutcomeSkippedNoWriteCredential || len(stager.inputs) != 0 {
				t.Fatal("missing PAT allowed a write")
			}

			continue
		}

		if stage.Outcome != operation.OutcomeStaged || len(stager.inputs) != 1 ||
			stager.inputs[0].BaseSHA != fixture.candidate.BaseSHA || stager.inputs[0].ExpectedTreeSHA != fixture.candidate.TreeSHA ||
			stage.Staging.Proposal.CompareURL != "https://github.com/clwsgruk/example/compare/"+fixture.candidate.BaseSHA+"..."+strings.Repeat("c", 40) {
			t.Fatalf("staging lost validated base/tree or compare URL: %+v", stage)
		}
	}
}
