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
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type stagedRepairFixture struct {
	archive   string
	candidate operation.RepairCandidate
	durableCandidate
	record databranch.OperationRecord
	audit  databranch.AuditRecord
	now    time.Time
}

func buildStagedRepairFixture(t *testing.T) stagedRepairFixture {
	t.Helper()

	return buildStagedRepairWorkflowFixture(t, operation.MonitorWorkflow)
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
		FailedHeadSHA: strings.Repeat("d", 40), WorkflowPath: ".github/workflows/build.yml",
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

	validation := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-validation", OperationID: opID,
		Kind: operation.KindRepair, Run: &run, RepairIteration: 1, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeValidated, OccurredAt: now.Add(-time.Minute),
		Subject: operation.Subject{Repository: repository, FindingID: findingID}, Actor: "github-actions[bot]",
		Evidence: []operation.EvidenceRef{
			{
				Kind: "repair-candidate", Name: "candidate", Digest: digestStageFixture(archive.Bytes()),
				RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: now.Add(60 * 24 * time.Hour), Redacted: true,
			},
		},
	}

	digest, err := databranch.EventDigest(validation)
	if err != nil {
		t.Fatal(err)
	}

	bundle, err := operation.DecodeCandidateBundle(archive.Bytes(), validation)
	if err != nil {
		t.Fatal(err)
	}

	fixture := stagedRepairFixture{
		archive: archivePath, candidate: manifest, durableCandidate: durableCandidate{validation: validation, bundle: bundle}, now: now,
		record: databranch.OperationRecord{
			SchemaVersion: databranch.RecordSchemaVersion, TerminalEventID: validation.EventID,
			Events: []databranch.EventReference{{EventID: validation.EventID, PayloadDigest: digest, Outcome: validation.Outcome, Status: validation.Status, OccurredAt: validation.OccurredAt}},
			Operation: databranch.Operation{
				ID: opID, Kind: validation.Kind, Subject: validation.Subject, Outcome: validation.Outcome, Status: validation.Status, Evidence: validation.Evidence,
				Budget: &databranch.RepairBudget{MaxIterations: operation.MaxRepairIterations, UsedIterations: 1}, Phases: []databranch.Phase{{Run: run, Status: databranch.PhaseSuccess}},
			},
		},
		audit: databranch.AuditRecord{
			SchemaVersion: databranch.RecordSchemaVersion, EventID: validation.EventID, PayloadDigest: digest, Accepted: true,
			Entry: databranch.AuditEntry{EventID: validation.EventID, OperationID: opID, Kind: validation.Kind, Status: validation.Status, Outcome: validation.Outcome, Run: &run, Actor: validation.Actor},
		},
	}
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

func (f stagedRepairFixture) stageCandidate(t *testing.T, writable bool) (operation.Envelope, []StageInput) {
	t.Helper()

	stager := &stagingRecorder{}
	options := stageOptions{attempt: 3, root: t.TempDir(), canWrite: writable, now: f.now}

	stage, err := stagePublishedRepair(t.Context(), stager, f.record, f.audit, f.durableCandidate, options)
	if err != nil {
		t.Fatalf("execute trusted stage: %v", err)
	}

	if stage.Staging == nil {
		t.Fatal("missing staging details")
	}

	if got, want := stage.Staging.ValidationEventID, f.validation.EventID; got != want {
		t.Errorf("validation event ID = %q, want %q", got, want)
	}

	if got, want := stage.Staging.ValidationAttempt, f.validation.Run.Attempt; got != want {
		t.Errorf("validation attempt = %d, want %d", got, want)
	}

	if got, want := stage.Staging.CandidateDigest, f.validation.Evidence[0].Digest; got != want {
		t.Errorf("candidate digest = %q, want %q", got, want)
	}

	return stage, stager.inputs
}

func TestTrustedStagingBindsCandidateToTheForkCommit(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)

	t.Run("without write credential", func(t *testing.T) {
		stage, inputs := fixture.stageCandidate(t, false)
		if got, want := stage.Outcome, operation.OutcomeSkippedNoWriteCredential; got != want {
			t.Errorf("outcome = %q, want %q", got, want)
		}

		if got := len(inputs); got != 0 {
			t.Errorf("stager calls = %d, want 0", got)
		}

		if got := stage.Staging.Proposal; got != nil {
			t.Errorf("proposal = %+v, want nil", got)
		}
	})

	t.Run("with write credential", func(t *testing.T) {
		stage, inputs := fixture.stageCandidate(t, true)
		if got, want := stage.Outcome, operation.OutcomeStaged; got != want {
			t.Errorf("outcome = %q, want %q", got, want)
		}

		if got := len(inputs); got != 1 {
			t.Fatalf("stager calls = %d, want 1", got)
		}

		if got, want := inputs[0].ExpectedTreeSHA, fixture.candidate.TreeSHA; got != want {
			t.Errorf("stager tree SHA = %q, want %q", got, want)
		}

		if got := len(inputs[0].Commits); got != 1 {
			t.Errorf("stager commit count = %d, want 1", got)
		}

		proposal := stage.Staging.Proposal
		if proposal == nil {
			t.Fatal("missing staged proposal")
		}

		if got, want := proposal.PatchDigest, fixture.candidate.PatchDigest; got != want {
			t.Errorf("proposal patch digest = %q, want %q", got, want)
		}

		if got, want := proposal.StagingCommitSHA, strings.Repeat("c", 40); got != want {
			t.Errorf("proposal staging commit SHA = %q, want %q", got, want)
		}
	})
}

func TestTrustedStagingRejectsUnacceptedOrMisboundValidation(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	for _, name := range []string{"no patch", "wrong operation", "unaccepted", "changed payload", "wrong terminal event", "expired", "no change", "at expiry"} {
		t.Run(name, func(t *testing.T) {
			published, audit, record := fixture.durableCandidate, fixture.audit, fixture.record
			validation := &published.validation
			now := fixture.now

			switch name {
			case "at expiry":
				now = validation.Evidence[0].ExpiresAt
			case "no change":
				validation.Outcome, validation.Status = operation.OutcomeNoChange, operation.StatusSkipped
			case "no patch":
				validation.Outcome, validation.Status = operation.OutcomeNoPatch, operation.StatusFailed
			case "wrong operation":
				audit.Entry.OperationID = "wrong-operation"
			case "unaccepted":
				audit.Accepted = false
			case "changed payload":
				validation.Reason = "changed after publication"
			case "wrong terminal event":
				record.TerminalEventID = "different-accepted-event"
			case "expired":
				now = now.Add(61 * 24 * time.Hour)
			}

			stager := &stagingRecorder{}

			_, err := stagePublishedRepair(t.Context(), stager, record, audit, published, stageOptions{attempt: 3, root: t.TempDir(), canWrite: true, now: now})
			if !errors.Is(err, errStagingPublication) || len(stager.inputs) != 0 {
				t.Fatalf("invalid validation reached GitHub: %v %+v", err, stager.inputs)
			}
		})
	}
}

func TestTrustedStagingRejectsCorruptArchiveBeforeEffects(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	if err := os.WriteFile(fixture.archive, []byte("bad artifact"), 0o600); err != nil {
		t.Fatalf("write corrupt archive fixture: %v", err)
	}

	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}

	files, _ := publishedRepairFiles(t, fixture, validation)
	if _, err := readDurableCandidate(t.Context(), files, validation.Run.Repository, "0123456789abcdef0123456789abcdef01234567", fixture.record); !errors.Is(err, operation.ErrInvalid) {
		t.Fatalf("corrupt archive: %v", err)
	}
}

func TestPublishedStageRechecksScopeBeforeWriting(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	stager := &stagingRecorder{}
	checks := 0
	options := stageOptions{
		attempt: 3, root: t.TempDir(), canWrite: true, now: fixture.now,
		authorize: func(_ context.Context, expiresAt time.Time) error {
			checks++
			if !expiresAt.Equal(fixture.validation.Evidence[0].ExpiresAt) || checks > 1 {
				return ErrStagingObsolete
			}

			return nil
		},
	}

	stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, fixture.durableCandidate, options)
	if err != nil || stage.Outcome != operation.OutcomeWorkerError || stage.Staging.Proposal != nil || checks != 2 {
		t.Fatalf("staging recheck outcome=%s, err=%v, checks=%d", stage.Outcome, err, checks)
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
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}
	run := *validation.Run
	run.Attempt++
	options := DurableStaging{Run: run, OperationID: validation.OperationID, ValidationID: validation.EventID}

	files, fixtureArchive := publishedRepairFiles(t, fixture, validation)

	if !stagingClaimOwns(fixture.record, options) {
		t.Fatal("same-run stage retry was not recognized")
	}

	wrong := options

	wrong.Run.ID++
	if stagingClaimOwns(fixture.record, wrong) {
		t.Fatal("another run was allowed to stage the candidate")
	}

	read, err := readDurableCandidate(t.Context(), files, run.Repository, "0123456789abcdef0123456789abcdef01234567", fixture.record)
	if err != nil || read.validation.Evidence[0].Digest != operation.PayloadDigest(fixtureArchive) || read.validation.Run.Attempt != 2 {
		t.Fatalf("could not read exact durable candidate: %v", err)
	}

	directory := t.TempDir()

	for _, writable := range []bool{false, true} {
		stager := &stagingRecorder{}

		stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, read, stageOptions{
			attempt: run.Attempt, root: directory, canWrite: writable, now: fixture.now.Add(8 * 24 * time.Hour),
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

func publishedRepairFiles(t *testing.T, fixture stagedRepairFixture, validation operation.Envelope) (testDurableRepairFiles, []byte) {
	t.Helper()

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

	return files, fixtureArchive
}

func TestRevisionRestoresExactPredecessorPatchAfterUploadExpiry(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}

	files, _ := publishedRepairFiles(t, fixture, validation)
	binding := AdmissionBinding{
		Subject: validation.Subject, Lineage: operation.Lineage{ParentOperationID: validation.OperationID},
		RepairIteration: validation.RepairIteration,
	}
	afterRetention := fixture.now.Add(8 * 24 * time.Hour)

	ref, err := binding.RevisionEvidence(fixture.record.Operation, validation.EventID, afterRetention)
	if err != nil {
		t.Fatal(err)
	}

	request := Request{Run: operation.Run{Repository: validation.Run.Repository, ID: 102, Attempt: 1, Workflow: "decision.yml"}}
	path := filepath.Join(t.TempDir(), "previous.patch")

	const revision = "0123456789abcdef0123456789abcdef01234567"
	if err := durableRevisionPatch(t.Context(), files, binding, &request, revision, path, fixture.record, ref); err != nil {
		t.Fatal(err)
	}

	patch, err := os.ReadFile(path)
	if err != nil || digestStageFixture(patch) != fixture.candidate.PatchDigest || request.BaseSHA != fixture.candidate.BaseSHA ||
		request.FailedHeadSHA != fixture.candidate.FailedHeadSHA || request.WorkflowPath != fixture.candidate.WorkflowPath {
		t.Fatalf("restored revision differs from validated predecessor: %+v, %v", request, err)
	}

	if _, err := binding.RevisionEvidence(fixture.record.Operation, validation.EventID, ref.ExpiresAt); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("expired authorization accepted: %v", err)
	}
}
