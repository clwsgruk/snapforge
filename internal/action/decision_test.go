package action

import (
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const testBinding = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func decisionFixture() (databranch.Dashboard, DecisionRequest) {
	occurredAt := time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC)
	action := databranch.PendingAction{
		ID: "action-proposal", Repository: "snapcrafters/example", FindingID: "finding-build", OperationID: "op-repair-one",
		ProposalID: "proposal-one", State: databranch.ActionPending, BindingHash: testBinding,
		CreatedAt: occurredAt.Add(-time.Hour), ExpiresAt: occurredAt.Add(time.Hour), Review: &databranch.ProposalReview{},
	}
	request := DecisionRequest{
		OperationID: "op-decision-req-one", RequestID: "req-one", Action: operation.ActionApprove,
		SubjectID: action.ID, ExpectedBinding: testBinding, Actor: operation.OperatorActor,
		Subject: operation.Subject{
			Repository: action.Repository, FindingID: action.FindingID, ProposalID: action.ProposalID, ActionID: action.ID,
		},
		Lineage: operation.Lineage{ParentOperationID: action.OperationID},
		Run:     operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 42, Attempt: 1}, OccurredAt: occurredAt,
	}

	return databranch.Dashboard{
		Findings: []observation.Finding{{
			ID: action.FindingID, Repository: action.Repository, Status: observation.FindingOpen,
		}},
		Classifications: []observation.Classification{{
			FindingID: action.FindingID, Repository: action.Repository, Revision: 1, Authoritative: true,
			Disposition: observation.NonTransient, Summary: "native source defect",
		}},
		PendingActions: []databranch.PendingAction{action},
		AllowedControls: []databranch.Control{{
			Action: string(operation.ActionApprove), SubjectID: action.ID, BindingHash: testBinding, Enabled: true,
		}},
	}, request
}

func TestEvaluateReplaysOriginalOutcomeBeforeCurrentPolicy(t *testing.T) {
	dashboard, request := decisionFixture()

	approved, err := Evaluate(dashboard, request)
	if err != nil {
		t.Fatalf("Evaluate(): %v", err)
	}

	dashboard.Operations = []databranch.Operation{{
		ID: request.OperationID, Kind: operation.KindDecision, RequestID: request.RequestID, Status: approved.Status,
		Outcome: approved.Outcome, Reason: approved.Reason, Subject: approved.Subject, Lineage: approved.Lineage, Intent: approved.Intent,
	}}
	dashboard.PendingActions[0].BindingHash = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	request.Run.ID++
	request.Run.Attempt = 1

	replay, err := Evaluate(dashboard, request)
	if err != nil {
		t.Fatalf("replay Evaluate(): %v", err)
	}

	if replay.Outcome != operation.OutcomeApproved || replay.Reason != approved.Reason || replay.EventID == approved.EventID {
		t.Fatalf("replay = %+v, original = %+v", replay, approved)
	}
}

func TestEvaluateApprovalBinding(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*DecisionRequest)
		want   operation.Outcome
	}{
		{"unchanged", func(*DecisionRequest) {}, operation.OutcomeApproved},
		{"binding", func(r *DecisionRequest) {
			r.ExpectedBinding = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		}, operation.OutcomeStaleBinding},
		{"repository", func(r *DecisionRequest) { r.Subject.Repository = "snapcrafters/other" }, operation.OutcomeStaleBinding},
		{"proposal", func(r *DecisionRequest) { r.Subject.ProposalID = "proposal-other" }, operation.OutcomeStaleBinding},
		{"lineage", func(r *DecisionRequest) { r.Lineage.ParentOperationID = "op-repair-other" }, operation.OutcomeStaleBinding},
		{"at expiry", func(r *DecisionRequest) { r.OccurredAt = r.OccurredAt.Add(time.Hour) }, operation.OutcomeExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := decisionFixture()
			tc.change(&request)

			envelope, err := Evaluate(dashboard, request)
			if err != nil || envelope.Outcome != tc.want {
				t.Fatalf("Evaluate() outcome = %s, err = %v, want %s", envelope.Outcome, err, tc.want)
			}
		})
	}
}

func TestEvaluateRevisionRequiresRemainingBudget(t *testing.T) {
	dashboard, request := decisionFixture()
	request.Action = operation.ActionRevise
	request.Guidance = "Preserve the packaged icon path"
	dashboard.AllowedControls = []databranch.Control{{
		Action: string(operation.ActionRevise), SubjectID: request.SubjectID, BindingHash: testBinding, Enabled: true,
	}}
	dashboard.Operations = []databranch.Operation{{
		ID: request.Lineage.ParentOperationID, Kind: operation.KindRepair, Status: operation.StatusSucceeded,
		Budget: &databranch.RepairBudget{MaxIterations: 3, UsedIterations: 3},
	}}

	envelope, err := Evaluate(dashboard, request)
	if err != nil {
		t.Fatalf("Evaluate(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeStaleBinding {
		t.Fatalf("exhausted revision outcome = %s", envelope.Outcome)
	}

	dashboard.Operations[0].Budget.UsedIterations = 1

	envelope, err = Evaluate(dashboard, request)
	if err != nil {
		t.Fatalf("remaining-budget Evaluate(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeRevisionRequested {
		t.Fatalf("remaining-budget outcome = %s", envelope.Outcome)
	}
}

func TestEvaluateAuthorizesEligibleRepairRetry(t *testing.T) {
	dashboard, request := decisionFixture()
	dashboard.PendingActions = nil
	dashboard.Operations = []databranch.Operation{{
		ID: "op-repair-old", Kind: operation.KindRepair, Status: operation.StatusFailed,
		Outcome: operation.OutcomeValidationExhausted, OperatorRetryAllowed: true,
		Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-build"},
	}}
	request.OperationID = "op-decision-req-retry"
	request.RequestID = "req-retry"
	request.Action = operation.ActionRetry
	request.SubjectID = "op-repair-old"
	request.ExpectedBinding = ""
	request.Subject = dashboard.Operations[0].Subject
	request.Lineage = operation.Lineage{RetryOf: "op-repair-old"}
	dashboard.AllowedControls = []databranch.Control{{
		Action: string(operation.ActionRetry), SubjectID: request.SubjectID, Enabled: true,
	}}

	envelope, err := Evaluate(dashboard, request)
	if err != nil {
		t.Fatalf("Evaluate(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeRetryRequested || envelope.Lineage.RetryOf != "op-repair-old" {
		t.Fatalf("retry envelope = %+v", envelope)
	}
}

func TestNewClassificationRevokesPreviouslyOfferedRepairRevision(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authoritative bool
		disposition   observation.Disposition
	}{
		{"review required", false, observation.NonTransient},
		{"blocked", true, observation.Blocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := decisionFixture()
			request.Action = operation.ActionRevise
			request.Guidance = "Keep the existing icon path"
			dashboard.AllowedControls[0].Action = string(operation.ActionRevise)
			dashboard.Operations = []databranch.Operation{{
				ID: request.Lineage.ParentOperationID, Kind: operation.KindRepair, Status: operation.StatusSucceeded,
				Budget: &databranch.RepairBudget{MaxIterations: 3, UsedIterations: 1},
			}}
			latest := dashboard.Classifications[0]
			latest.Revision++

			latest.Authoritative = tc.authoritative
			latest.Disposition = tc.disposition

			dashboard.Classifications = append(dashboard.Classifications, latest)

			envelope, err := Evaluate(dashboard, request)
			if err != nil || envelope.Outcome != operation.OutcomeStaleBinding {
				t.Fatalf("stale classification authorized repair: %+v, err = %v", envelope, err)
			}
		})
	}
}
