package main

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestMonitorReportShowsMissingPublicationAndExactProposalLinks(t *testing.T) {
	const repository = "clwsgruk/snapforge"

	run := operation.Run{Repository: repository, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 3, JobID: 250}
	owner := &operation.ClaimOwner{Run: run, Ref: "refs/heads/gha"}
	item := snapshot.Operation{
		ID: "op-repair", Owner: owner, Kind: operation.KindRepair, Outcome: operation.OutcomeValidated,
		Subject: operation.Subject{Repository: "snapcrafters/example"}, Reason: "validated | patch",
	}
	baseSHA, forkSHA := strings.Repeat("b", 40), strings.Repeat("c", 40)

	var text strings.Builder

	report := ledger.MonitorReport{
		Run: run, DataSHA: strings.Repeat("a", 40), Operations: []snapshot.Operation{item},
		Proposals: []snapshot.PendingAction{{
			OperationID: item.ID, Repository: item.Subject.Repository, State: snapshot.ActionPending,
			Review: &snapshot.ProposalReview{BaseSHA: baseSHA, StagingCommitSHA: forkSHA, StagingRepository: "clwsgruk/example"},
		}},
		Receipts: map[string][]ledger.MonitorPhaseReceipt{item.ID: {{
			Path:    "publication/results/42/3/stage/op-repair.json",
			Receipt: ledger.ResultReceipt{Handoff: ledger.ResultHandoff{Phase: ledger.PhaseStage}, Outcome: operation.OutcomeSkippedNoWriteCredential},
		}}},
	}

	writeMonitorReport(&text, report, "https://dashboard.example/")

	for _, want := range []string{
		"No durable scan receipt",
		"https://github.com/clwsgruk/snapforge/actions/runs/42/job/250",
		"https://github.com/clwsgruk/example/compare/" + baseSHA + "..." + forkSHA,
		"https://dashboard.example/workflows/operations/op-repair",
		"Staging skipped-no-write-credential",
		"validated &#124; patch",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("report missing %q: %s", want, text.String())
		}
	}
}
