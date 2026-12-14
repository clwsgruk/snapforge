package ledger

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestDirectStageBindsApprovalToValidatedCandidate(t *testing.T) {
	t.Parallel()

	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	subject := operation.Subject{Repository: "snapcrafters/repository", FindingID: "finding-source-defect"}
	original, _, candidate := directRepairFixture(t, run, "op-repair-stage", subject)
	base := testBase()
	base.Dashboard.Findings = []observation.Finding{{ID: subject.FindingID, Repository: subject.Repository, Status: observation.FindingOpen}}
	base.Dashboard.Classifications = []observation.Classification{{ID: "defect", FindingID: subject.FindingID, Repository: subject.Repository, Summary: "Source defect", Disposition: observation.NonTransient, Authoritative: true}}
	claim := databranch.Operation{ID: original.OperationID, Kind: operation.KindRepair, Subject: subject, Status: operation.StatusPending, Owner: directOwner(run), CreatedAt: testPublishTime, UpdatedAt: testPublishTime, Phases: []databranch.Phase{}}
	base.Dashboard.Operations = []databranch.Operation{claim}
	base.Operations[claim.ID] = databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: claim, Events: []databranch.EventReference{}}
	validated, _ := applyChange(t, base, original)
	proposal := operation.StagedProposal{
		BaseSHA: candidate.BaseSHA, TreeSHA: candidate.TreeSHA, PatchDigest: candidate.PatchDigest,
		StagingRepository: "clwsgruk/repository", StagingBranch: "maintenance/finding-0123456789abcdef",
		StagingCommitSHA: strings.Repeat("c", 40), PRTitle: candidate.PRTitle,
	}
	proposal.CompareURL = "https://github.com/" + proposal.StagingRepository + "/compare/" + proposal.BaseSHA + "..." + proposal.StagingCommitSHA
	stage := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-stage", OperationID: original.OperationID, Kind: operation.KindRepair,
		Run: &run, RepairIteration: original.RepairIteration, Subject: subject, OccurredAt: original.OccurredAt.Add(time.Minute), Status: operation.StatusSucceeded, Outcome: operation.OutcomeStaged,
		Staging: &operation.RepairStaging{ValidationEventID: original.EventID, ValidationAttempt: run.Attempt, CandidateDigest: original.Evidence[0].Digest, Proposal: &proposal},
	}
	handoff := databranch.ResultHandoff{OperationID: stage.OperationID, RunID: run.ID, RunAttempt: run.Attempt, Phase: databranch.PhaseStage, ArtifactID: 12}
	wrong := *stage.Staging
	wrong.CandidateDigest = operation.PayloadDigest([]byte("other candidate"))
	mismatched := stage

	mismatched.Staging = &wrong
	if _, _, err := applyDirectResult(validated, handoff, directResult{event: mismatched}, false, testOptions()); !errors.Is(err, ErrBindingConflict) {
		t.Fatalf("different candidate error = %v", err)
	}

	for _, obsolete := range []bool{false, true} {
		state, err := cloneState(validated)
		if err != nil {
			t.Fatal(err)
		}

		if obsolete {
			state.Dashboard.Findings[0].Status = observation.FindingResolved
		}

		change, receipt, err := applyDirectResult(state, handoff, directResult{event: stage, stagedCandidate: &candidate}, false, testOptions())
		if err != nil || !receipt.Accepted || len(change.Dashboard.PendingActions) != 1 {
			t.Fatalf("publish stage: %+v, %v", receipt, err)
		}

		action := change.Dashboard.PendingActions[0]

		review := action.Review
		if review == nil || review.RepairSummary != candidate.Summary || review.IssueSummary != candidate.IssueSummary ||
			review.HowToTest != candidate.HowToTest || review.ValidationDigest != original.Evidence[0].Digest || review.PatchDigest != candidate.PatchDigest || review.StagingCommitSHA != proposal.StagingCommitSHA || !action.ExpiresAt.Equal(original.Evidence[0].ExpiresAt) {
			t.Fatalf("incorrect candidate approval: %+v", action)
		}

		if len(change.Dashboard.AllowedControls) != 1 || change.Dashboard.AllowedControls[0].Action != string(operation.ActionScan) {
			t.Fatalf("published approval before remediation settled: %+v", change.Dashboard.AllowedControls)
		}

		change, err = finishMonitorReviews(advanceState(t, state, change), run, []operation.Run{run}, testOptions())
		if err != nil {
			t.Fatal(err)
		}

		var verbs []string

		for _, control := range change.Dashboard.AllowedControls {
			if control.SubjectID == action.ID {
				verbs = append(verbs, control.Action)
			}
		}

		want := []string{"approve", "reject", "revise"}
		if obsolete {
			want = []string{"reject"}
		}

		slices.Sort(verbs)

		if !slices.Equal(verbs, want) {
			t.Fatalf("obsolete=%v controls=%v want=%v", obsolete, verbs, want)
		}
	}
}
