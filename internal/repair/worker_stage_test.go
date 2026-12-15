package repair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type stagedRepairFixture struct {
	archive []byte

	durableCandidate
	record databranch.OperationRecord
	audit  databranch.AuditRecord
	now    time.Time
}

func buildStagedRepairFixture(t *testing.T) stagedRepairFixture {
	t.Helper()

	const repository, findingID, opID = "snapcrafters/example", "finding-one", "repair-one"

	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 101, Attempt: 2}
	now := time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)
	archive := stagedCandidateArchive(t, run, repository, findingID, opID)

	validation := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-validation", OperationID: opID,
		Kind: operation.KindRepair, Run: &run, RepairIteration: 1, Status: operation.StatusSucceeded,
		Outcome: operation.OutcomeValidated, OccurredAt: now.Add(-time.Minute),
		Subject: operation.Subject{Repository: repository, FindingID: findingID}, Actor: "github-actions[bot]",
		Evidence: []operation.EvidenceRef{
			{
				Kind: "repair-candidate", Name: "candidate", Digest: operation.PayloadDigest(archive),
				RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: now.Add(60 * 24 * time.Hour), Redacted: true,
			},
		},
	}

	digest, err := databranch.EventDigest(validation)
	if err != nil {
		t.Fatal(err)
	}

	bundle, err := operation.DecodeCandidateBundle(archive, validation)
	if err != nil {
		t.Fatal(err)
	}

	fixture := stagedRepairFixture{
		archive: archive, durableCandidate: durableCandidate{validation: validation, bundle: bundle}, now: now,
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

func stagedCandidateArchive(t *testing.T, run operation.Run, repository, findingID, opID string) []byte {
	t.Helper()

	patch := []byte("complete verified patch\n")
	log := []byte("passed")

	members := []candidateMember{{name: operation.RepairCandidatePatchPath, data: patch}}

	manifest := operation.RepairCandidate{
		SchemaVersion: operation.RepairCandidateSchemaVersion, OperationID: opID, Run: run,
		RepairIteration: 1, Repository: repository, FindingID: findingID, BaseSHA: strings.Repeat("a", 40),
		FailedHeadSHA: strings.Repeat("d", 40), WorkflowPath: ".github/workflows/build.yml",
		TreeSHA: strings.Repeat("b", 40), PatchDigest: operation.PayloadDigest(patch), SnapDigest: operation.PayloadDigest(log),
		PRTitle: "fix: restore packaging", Summary: "Restore the package build",
		Agent:   operation.RepairAgentStats{Model: "fixture"},
		Commits: []operation.RepairCommit{{Subject: "fix: restore packaging", Body: "Repair the package build.", Paths: []string{"snap/snapcraft.yaml"}}},
	}

	for _, name := range operation.RequiredRepairValidators() {
		logPath := "evidence/" + name + ".log"
		members = append(members, candidateMember{name: logPath, data: log})
		manifest.Validators = append(manifest.Validators, operation.RepairValidatorEvidence{
			ValidatorID: name, Status: "passed", Architecture: "amd64",
			Commands: []operation.RepairCommandEvidence{{Name: "check package", LogPath: logPath, LogDigest: manifest.SnapDigest}},
		})
	}

	encoded, err := manifest.Encode()
	if err != nil {
		t.Fatalf("encode candidate manifest: %v", err)
	}

	members = append(members, candidateMember{name: operation.RepairCandidateManifestPath, data: encoded})

	path := filepath.Join(t.TempDir(), "candidate.zip")
	if err := writeCandidateArchive(path, members); err != nil {
		t.Fatal(err)
	}

	archive, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return archive
}

func (f stagedRepairFixture) authorize(_ context.Context, expiresAt time.Time) error {
	if !expiresAt.Equal(f.validation.Evidence[0].ExpiresAt) {
		return ErrStagingObsolete
	}

	return nil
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

			_, err := stagePublishedRepair(t.Context(), stager, record, audit, published, stageOptions{attempt: 3, root: t.TempDir(), canWrite: true, now: now, authorize: fixture.authorize})
			if !errors.Is(err, errStagingPublication) || len(stager.inputs) != 0 {
				t.Fatalf("invalid validation reached GitHub: %v %+v", err, stager.inputs)
			}
		})
	}
}

func TestTrustedStagingRejectsCorruptArchiveBeforeEffects(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	fixture.archive = []byte("bad artifact")
	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}

	files := publishedRepairFiles(t, fixture, validation)
	if _, err := readDurableCandidate(t.Context(), files, validation.Run.Repository, "0123456789abcdef0123456789abcdef01234567", fixture.record); !errors.Is(err, operation.ErrInvalid) {
		t.Fatalf("corrupt archive: %v", err)
	}
}

func TestPublishedStageRequiresAuthorization(t *testing.T) {
	t.Parallel()

	f := buildStagedRepairFixture(t)
	stager := &stagingRecorder{}
	options := stageOptions{attempt: 3, root: t.TempDir(), canWrite: true, now: f.now}

	_, err := stagePublishedRepair(t.Context(), stager, f.record, f.audit, f.durableCandidate, options)
	if !errors.Is(err, errStageOptions) || len(stager.inputs) != 0 {
		t.Fatalf("missing authorization led to %d staging calls, err=%v", len(stager.inputs), err)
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
	fixture := buildStagedRepairFixture(t)
	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}
	run := *validation.Run
	run.Attempt++
	options := DurableStaging{Run: run, OperationID: validation.OperationID, ValidationID: validation.EventID}

	files := publishedRepairFiles(t, fixture, validation)

	if !stagingClaimOwns(fixture.record, options) {
		t.Fatal("same-run stage retry was not recognized")
	}

	wrong := options

	wrong.Run.ID++
	if stagingClaimOwns(fixture.record, wrong) {
		t.Fatal("another run was allowed to stage the candidate")
	}

	read, err := readDurableCandidate(t.Context(), files, run.Repository, "0123456789abcdef0123456789abcdef01234567", fixture.record)
	if err != nil || read.validation.Evidence[0].Digest != operation.PayloadDigest(fixture.archive) || read.validation.Run.Attempt != 2 {
		t.Fatalf("could not read exact durable candidate: %v", err)
	}

	directory := t.TempDir()

	for _, writable := range []bool{false, true} {
		stager := &stagingRecorder{}

		stage, err := stagePublishedRepair(t.Context(), stager, fixture.record, fixture.audit, read, stageOptions{
			attempt: run.Attempt, root: directory, canWrite: writable, now: fixture.now.Add(8 * 24 * time.Hour), authorize: fixture.authorize,
		})
		if err != nil || stage.Staging == nil || stage.Staging.ValidationAttempt != validation.Run.Attempt ||
			stage.Staging.CandidateDigest != validation.Evidence[0].Digest || stage.Staging.ValidationEventID != validation.EventID {
			t.Fatalf("stage binding after upload expiry = %+v, err=%v", stage, err)
		}

		if !writable {
			if stage.Outcome != operation.OutcomeSkippedNoWriteCredential || len(stager.inputs) != 0 || stage.Staging.Proposal != nil {
				t.Fatal("missing PAT allowed a write")
			}

			continue
		}

		proposal, manifest := stage.Staging.Proposal, fixture.bundle.Manifest
		if stage.Outcome != operation.OutcomeStaged || len(stager.inputs) != 1 || proposal == nil {
			t.Fatalf("expected one staging write: %+v", stage)
		}

		input := stager.inputs[0]
		if input.BaseSHA != manifest.BaseSHA || input.ExpectedTreeSHA != manifest.TreeSHA || !reflect.DeepEqual(input.Commits, manifest.Commits) {
			t.Fatalf("staged a different tree or commits: %+v", input)
		}

		if proposal.PatchDigest != manifest.PatchDigest || proposal.StagingCommitSHA != strings.Repeat("c", 40) ||
			proposal.CompareURL != "https://github.com/clwsgruk/example/compare/"+manifest.BaseSHA+"..."+proposal.StagingCommitSHA {
			t.Fatalf("incorrect staging proposal: %+v", proposal)
		}
	}
}

func publishedRepairFiles(t *testing.T, fixture stagedRepairFixture, validation operation.Envelope) testDurableRepairFiles {
	t.Helper()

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
		databranch.EvidencePath(validation.OperationID, validation.EventID, "candidate.zip"): fixture.archive,
		"runs/101/attempts/2/results/repair/" + validation.OperationID + ".json":             receipt,
	}

	return files
}

func TestRevisionRestoresExactPredecessorPatchAfterUploadExpiry(t *testing.T) {
	t.Parallel()

	fixture := buildStagedRepairFixture(t)
	validation := fixture.validation
	validation.Actor = fixture.audit.Entry.Actor
	fixture.record.Operation.Owner = &operation.ClaimOwner{Run: *validation.Run, Ref: "refs/heads/main"}

	files := publishedRepairFiles(t, fixture, validation)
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
	if err != nil || operation.PayloadDigest(patch) != fixture.bundle.Manifest.PatchDigest || request.BaseSHA != fixture.bundle.Manifest.BaseSHA ||
		request.FailedHeadSHA != fixture.bundle.Manifest.FailedHeadSHA || request.WorkflowPath != fixture.bundle.Manifest.WorkflowPath {
		t.Fatalf("restored revision differs from validated predecessor: %+v, %v", request, err)
	}

	if _, err := binding.RevisionEvidence(fixture.record.Operation, validation.EventID, ref.ExpiresAt); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("expired authorization accepted: %v", err)
	}
}
