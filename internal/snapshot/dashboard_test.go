package snapshot

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

const dashboardFixture = "../../fixtures/snapshot/dashboard.json"

func readDashboardFixture(t *testing.T) ([]byte, Dashboard) {
	t.Helper()

	data, err := os.ReadFile(dashboardFixture)
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	dashboard, err := DecodeDashboard(data)
	if err != nil {
		t.Fatalf("DecodeDashboard(fixture): %v", err)
	}

	return data, dashboard
}

func TestDashboardFixtureRoundTripsCanonically(t *testing.T) {
	t.Parallel()

	data, dashboard := readDashboardFixture(t)

	encoded, err := dashboard.Encode()
	if err != nil {
		t.Fatalf("Encode(): %v", err)
	}

	if !bytes.Equal(encoded, data) {
		t.Fatalf("re-encoded fixture differs from %s; keep the fixture in canonical Encode form", dashboardFixture)
	}

	again, err := DecodeDashboard(encoded)
	if err != nil {
		t.Fatalf("DecodeDashboard(encoded): %v", err)
	}

	reencoded, err := again.Encode()
	if err != nil || !bytes.Equal(reencoded, encoded) {
		t.Fatalf("second round trip is not stable: %v", err)
	}
}

func TestDashboardFixtureShowsAnIncompleteScan(t *testing.T) {
	t.Parallel()

	_, dashboard := readDashboardFixture(t)

	scan := dashboard.LastScan
	if scan == nil || scan.Status != ScanIncomplete || scan.ReturnedBatches >= scan.ExpectedBatches {
		t.Fatalf("last scan = %+v, want an incomplete scan with missing batches", scan)
	}

	stale := map[string]bool{}
	for _, coverage := range dashboard.Coverage {
		stale[coverage.Repository] = coverage.Stale

		if coverage.CollectedAt.IsZero() {
			t.Errorf("%s has no collected_at", coverage.Repository)
		}
	}

	for _, missing := range scan.MissingRepositories {
		if !stale[missing] {
			t.Errorf("missing repository %s is not marked stale", missing)
		}
	}

	if dashboard.ScanOverdue(dashboard.GeneratedAt) {
		t.Error("an incomplete scan 41 minutes before generation is reported overdue")
	}
}

func TestDashboardFixtureShowsAFailedRepairWithRetryLineage(t *testing.T) {
	t.Parallel()

	_, dashboard := readDashboardFixture(t)
	operations := map[string]Operation{}

	for _, op := range dashboard.Operations {
		operations[op.ID] = op
	}

	repair, ok := operations["op-repair-audacity-2"]
	if !ok {
		t.Fatal("fixture has no op-repair-audacity-2")
	}

	if got, want := repair.Label(), "Validation failed · 3 of 3 attempts"; got != want {
		t.Errorf("Label() = %q, want %q", got, want)
	}

	if !repair.OperatorRetryAllowed || repair.Attempts[2].FailedValidator != "snapcraft-native-lxd" {
		t.Errorf("repair retry=%t validator=%q, want a retryable failure naming the validator", repair.OperatorRetryAllowed, repair.Attempts[2].FailedValidator)
	}

	original, ok := operations[repair.Lineage.RetryOf]
	if !ok || original.Kind != operation.KindRepair || original.Outcome != operation.OutcomeTimeBudgetExhausted {
		t.Errorf("retry_of %q = %+v, want the earlier time-budget-exhausted repair", repair.Lineage.RetryOf, original)
	}

	if parent := operations[repair.Lineage.ParentOperationID]; parent.Outcome != operation.OutcomeRetryRequested || parent.RequestID != repair.RequestID {
		t.Errorf("parent %q = %+v, want the retry decision with the same request ID", repair.Lineage.ParentOperationID, parent)
	}

	for _, phase := range repair.Phases {
		if phase.Name == "stage" && phase.Status != PhaseSkipped {
			t.Errorf("stage phase = %q, want skipped for a failed repair", phase.Status)
		}

		if phase.Run.ID <= 0 || phase.Run.JobID <= 0 {
			t.Errorf("phase %q has no run and job link", phase.Name)
		}
	}

	for _, ref := range dashboard.EvidenceRefs() {
		if !ref.Redacted || ref.ExpiresAt.IsZero() || !strings.HasPrefix(ref.Digest, "sha256:") {
			t.Errorf("evidence %q is not a redacted, expiring, digested reference", ref.Name)
		}
	}
}

func TestOperationLabel(t *testing.T) {
	t.Parallel()

	budget := &RepairBudget{MaxIterations: 3, UsedIterations: 1}

	tests := []struct {
		name string
		op   Operation
		want string
	}{
		{name: "running repair", op: Operation{Kind: operation.KindRepair, Status: operation.StatusRunning, Budget: budget}, want: "running"},
		{name: "validated repair", op: Operation{Kind: operation.KindRepair, Status: operation.StatusSucceeded, Outcome: operation.OutcomeValidated, Budget: budget, Attempts: make([]Attempt, 1)}, want: "Validated · 1 of 3 attempts"},
		{name: "skipped apply", op: Operation{Kind: operation.KindApply, Status: operation.StatusSkipped, Outcome: operation.OutcomeSkippedNoWriteCredential}, want: "Skipped: no write credential"},
		{name: "approved decision", op: Operation{Kind: operation.KindDecision, Status: operation.StatusSucceeded, Outcome: operation.OutcomeApproved}, want: "approved"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.op.Label(); got != tc.want {
				t.Errorf("Label() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardFixtureCoversDecisionsAndEffects(t *testing.T) {
	t.Parallel()

	_, dashboard := readDashboardFixture(t)

	if dashboard.ApplicationVersion == "" || !dashboard.WritesEnabled {
		t.Errorf("application_version=%q writes_enabled=%t, want a producer version with writes enabled", dashboard.ApplicationVersion, dashboard.WritesEnabled)
	}

	bindings := map[string]string{}

	for _, action := range dashboard.PendingActions {
		bindings[action.ID] = action.BindingHash

		switch action.State {
		case ActionPending:
			if action.Review == nil || action.Review.StagingCommitSHA == "" || action.ProposalID == "" {
				t.Errorf("pending approval %s has no proposal review", action.ID)
			}
		case ActionSubmitted:
			if action.RequestID == "" || action.SubmittedAt.IsZero() {
				t.Errorf("submitted action %s has no request", action.ID)
			}
		}
	}

	bound := 0

	for _, control := range dashboard.AllowedControls {
		if control.BindingHash != "" {
			bound++

			if bindings[control.SubjectID] != control.BindingHash {
				t.Errorf("control %s on %s does not carry the action binding", control.Action, control.SubjectID)
			}
		}
	}

	if bound == 0 {
		t.Error("fixture has no control with a binding_hash")
	}

	effects := map[operation.Outcome]bool{}

	for _, op := range dashboard.Operations {
		if op.Kind == operation.KindApply {
			effects[op.Outcome] = true
		}

		for _, receipt := range op.Receipts {
			if receipt.URL == "" {
				t.Errorf("%s receipt %s has no URL", op.ID, receipt.Effect)
			}
		}
	}

	if !effects[operation.OutcomeSkippedNoWriteCredential] || !effects[operation.OutcomeAlreadyApplied] {
		t.Errorf("apply outcomes = %v, want a skipped and an already-applied effect", effects)
	}

	for _, entry := range dashboard.Audit {
		if strings.Contains(entry.Actor, "@") {
			t.Errorf("audit actor %q is an email address", entry.Actor)
		}
	}
}

func settings(document map[string]any) map[string]any {
	return document["settings"].(map[string]any)
}

func repair(document map[string]any) map[string]any {
	for _, value := range document["operations"].([]any) {
		op := value.(map[string]any)
		if op["id"] == "op-repair-audacity-2" {
			return op
		}
	}

	panic("fixture has no op-repair-audacity-2")
}

func attempts(document map[string]any) []any {
	return repair(document)["attempts"].([]any)
}

func firstEvidence(document map[string]any) map[string]any {
	return attempts(document)[0].(map[string]any)["evidence"].([]any)[0].(map[string]any)
}

func operationEvidence(document map[string]any) map[string]any {
	return repair(document)["evidence"].([]any)[0].(map[string]any)
}

func audit(document map[string]any) map[string]any {
	return document["audit"].([]any)[0].(map[string]any)
}

func submitted(document map[string]any) map[string]any {
	for _, value := range document["pending_actions"].([]any) {
		action := value.(map[string]any)
		if action["state"] == "submitted" {
			return action
		}
	}

	panic("fixture has no submitted action")
}

func receipt(document map[string]any) map[string]any {
	for _, value := range document["operations"].([]any) {
		if receipts, ok := value.(map[string]any)["receipts"].([]any); ok {
			return receipts[0].(map[string]any)
		}
	}

	panic("fixture has no receipt")
}

func lastScan(document map[string]any) map[string]any {
	return document["last_scan"].(map[string]any)
}
