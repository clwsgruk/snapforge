package ledger

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestDirectRepairCommitsExactPatchAndRejectsMismatchedStagingTree(t *testing.T) {
	t.Parallel()

	fake := newFakeGit()
	publisher := directTestPublisher(t, fake, nil)
	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	subject := operation.Subject{Repository: "snapcrafters/repository", FindingID: "finding-source-defect"}
	id := operation.AutomaticRepairID(subject.Repository, subject.FindingID)

	head, err := publisher.API.currentHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	dashboard := EmptyDashboard("test", testPublishTime)
	dashboard.Operations = []databranch.Operation{{
		ID: id, Kind: operation.KindRepair, Status: operation.StatusPending, Subject: subject,
		CreatedAt: testPublishTime, UpdatedAt: testPublishTime, Owner: directOwner(run), Phases: []databranch.Phase{},
	}}

	commit, err := publisher.commitChange(t.Context(), head, Change{Dashboard: dashboard})
	if err != nil {
		t.Fatal(err)
	}

	if err := publisher.API.updateDataRef(t.Context(), commit); err != nil {
		t.Fatal(err)
	}

	event, files, manifest := directRepairFixture(t, run, id, subject)
	handoff := databranch.ResultHandoff{
		RunID: run.ID, RunAttempt: run.Attempt, OperationID: id, Phase: databranch.PhaseRepair, ArtifactID: 8,
		PayloadDigest: operation.PayloadDigest(files["envelope.json"]),
	}

	head, err = publisher.API.currentHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	origin := ActionsRun{CreatedAt: testPublishTime, Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}

	result, err := readDirectArchive(encodeTestArchive(t, files), handoff, origin)
	if err != nil {
		t.Fatal(err)
	}

	receipt, err := publisher.commitDirectResult(t.Context(), head, handoff, result)
	if err != nil || !receipt.Accepted || receipt.Outcome != operation.OutcomeValidated {
		t.Fatalf("validate and publish repair receipt = %+v, err=%v", receipt, err)
	}

	patchPath := databranch.EvidencePath(event.OperationID, event.EventID, operation.RepairCandidatePatchPath)

	patch, err := publisher.API.fileAtPath(t.Context(), patchPath, receipt.CommitSHA)
	if err != nil || operation.PayloadDigest(patch) != manifest.PatchDigest {
		t.Fatalf("durable patch = %q, err=%v", patch, err)
	}

	archivePath := databranch.EvidencePath(event.OperationID, event.EventID, "candidate.zip")

	archive, err := publisher.API.fileAtPath(t.Context(), archivePath, receipt.CommitSHA)
	if err != nil || !bytes.Equal(archive, files["candidate.zip"]) {
		t.Fatalf("durable archive did not retain the exact uploaded bytes: %v", err)
	}

	stage := event

	stage.Staging = &operation.RepairStaging{
		ValidationEventID: event.EventID, ValidationAttempt: event.Run.Attempt, CandidateDigest: event.Evidence[0].Digest,
		Proposal: &operation.StagedProposal{
			BaseSHA: manifest.BaseSHA, TreeSHA: strings.Repeat("f", 40),
			PatchDigest: manifest.PatchDigest, PRTitle: manifest.PRTitle,
		},
	}
	if _, err := publisher.API.verifiedStagedCandidate(t.Context(), Head{CommitSHA: receipt.CommitSHA}, stage); !errors.Is(err, ErrBindingConflict) {
		t.Fatalf("different staged tree error=%v", err)
	}

	stage.Staging.Proposal.TreeSHA = manifest.TreeSHA

	verified, err := publisher.API.verifiedStagedCandidate(t.Context(), Head{CommitSHA: receipt.CommitSHA}, stage)
	if err != nil || verified.Summary != manifest.Summary || verified.HowToTest != manifest.HowToTest {
		t.Fatalf("verified staged candidate = %+v, error=%v", verified, err)
	}

	stage.Subject.FindingID = "other"
	if _, err := publisher.API.verifiedStagedCandidate(t.Context(), Head{CommitSHA: receipt.CommitSHA}, stage); !errors.Is(err, ErrBindingConflict) {
		t.Fatalf("different finding error=%v", err)
	}
}

func directRepairFixture(t *testing.T, run operation.Run, id string, subject operation.Subject) (operation.Envelope, map[string][]byte, operation.RepairCandidate) {
	t.Helper()

	patch := []byte("diff --git a/snap/snapcraft.yaml b/snap/snapcraft.yaml\n-new: false\n+new: true\n")
	manifest := operation.RepairCandidate{
		SchemaVersion: operation.RepairCandidateSchemaVersion, OperationID: id, Run: run, RepairIteration: 1,
		Repository: subject.Repository, FindingID: subject.FindingID,
		BaseSHA: strings.Repeat("a", 40), TreeSHA: strings.Repeat("b", 40),
		PatchDigest: operation.PayloadDigest(patch), SnapDigest: operation.PayloadDigest([]byte("snap")),
		PRTitle: "fix(build): repair native snap build", Summary: "Repair the native build.",
		IssueSummary: "The patch is stale.", HowToTest: "Check that the pull step succeeds.",
		Commits: []operation.RepairCommit{{Subject: "fix(build): repair native snap build", Body: "Explain the native build repair.", Paths: []string{"snap/snapcraft.yaml"}}},
		Agent:   operation.RepairAgentStats{Model: "openrouter/model"},
	}

	members := map[string][]byte{operation.RepairCandidatePatchPath: patch}

	for _, id := range operation.RequiredRepairValidators() {
		logPath := "evidence/" + id + ".log"
		members[logPath] = []byte("validated\n")
		manifest.Validators = append(manifest.Validators, operation.RepairValidatorEvidence{
			ValidatorID: id, Status: "passed", Architecture: "amd64", UnvalidatedArchitectures: []string{},
			Commands: []operation.RepairCommandEvidence{{Name: id, LogPath: logPath, LogDigest: operation.PayloadDigest(members[logPath])}},
		})
	}

	encoded, err := manifest.Encode()
	if err != nil {
		t.Fatal(err)
	}

	members[operation.RepairCandidateManifestPath] = encoded
	archive := encodeTestArchive(t, members)
	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-direct-repair", OperationID: id, Kind: operation.KindRepair, Run: &run,
		Subject: subject, RepairIteration: 1, OccurredAt: testPublishTime.Add(time.Minute), Status: operation.StatusSucceeded, Outcome: operation.OutcomeValidated,
		Evidence: []operation.EvidenceRef{{
			Name: "repair-candidate-direct", Kind: "repair-candidate", Digest: operation.PayloadDigest(archive),
			RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: testPublishTime.Add(time.Hour), Redacted: true,
		}},
	}

	payload, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	return event, map[string][]byte{"envelope.json": payload, "candidate.zip": archive}, manifest
}

func TestDirectRejectedPatchIsBoundAndSecretFree(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		patch   []byte
		wantErr bool
	}{
		{name: "safe patch", patch: []byte("+version: 2\n")},
		{name: "credential shaped patch", patch: []byte("+token=sk-or-v1-synthetic1234567890abcdef\n"), wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
			ref := operation.PublicEvidenceRef{
				Name: "round-3.patch", Kind: operation.PublicEvidencePatch, Iteration: 3,
				Size: len(test.patch), Digest: operation.PayloadDigest(test.patch),
			}
			event := operation.Envelope{
				SchemaVersion: operation.SchemaVersion, EventID: "evt-direct-rejected", OperationID: "op-direct-repair",
				Kind: operation.KindRepair, Run: &run, RepairIteration: 3, OccurredAt: testPublishTime,
				Status: operation.StatusFailed, Outcome: operation.OutcomeValidationExhausted, PublicEvidence: []operation.PublicEvidenceRef{ref},
				RepairAttempts: []operation.RepairAttemptSummary{{
					Iteration: 3, Outcome: operation.RepairAttemptRejected, StartedAt: testPublishTime.Add(-time.Minute),
					CompletedAt: testPublishTime, PatchDigest: ref.Digest,
					Validators: []operation.RepairValidatorSummary{{Name: "github-workflow", Status: "failed"}},
				}},
			}

			payload, err := operation.Encode(event)
			if err != nil {
				t.Fatal(err)
			}

			archive := encodeTestArchive(t, map[string][]byte{"envelope.json": payload, ref.MemberPath(): test.patch})
			handoff := databranch.ResultHandoff{
				ArtifactID: 1, PayloadDigest: operation.PayloadDigest(payload), OperationID: event.OperationID,
				Phase: databranch.PhaseRepair, RunID: run.ID, RunAttempt: run.Attempt,
			}
			origin := ActionsRun{CreatedAt: testPublishTime, Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}

			result, err := readDirectArchive(archive, handoff, origin)
			if test.wantErr {
				if !errors.Is(err, ErrArtifactBinding) {
					t.Fatalf("credential-shaped patch error = %v", err)
				}

				return
			}

			if err != nil || len(result.evidence.files) != 1 || !bytes.Equal(result.evidence.files[0].Content, test.patch) {
				t.Fatalf("safe patch was not retained exactly: %+v, %v", result.evidence, err)
			}
		})
	}
}
