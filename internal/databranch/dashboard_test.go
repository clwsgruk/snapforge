package databranch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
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
}

func TestDashboardPreservesClaimRefAfterBranchRename(t *testing.T) {
	t.Parallel()

	_, dashboard := readDashboardFixture(t)
	owner := operation.ClaimOwner{Run: dashboard.LastScan.Run, Ref: "refs/heads/gha"}
	dashboard.Operations[0].Owner = &owner

	data, err := dashboard.Encode()
	if err != nil {
		t.Fatal(err)
	}

	got, err := DecodeDashboard(data)
	if err != nil {
		t.Fatal(err)
	}

	if got.Operations[0].Owner == nil || *got.Operations[0].Owner != owner {
		t.Fatalf("historical claim owner = %+v, want %+v", got.Operations[0].Owner, owner)
	}
}

func TestDashboardEncodingIgnoresJSONLayout(t *testing.T) {
	want, dashboard := readDashboardFixture(t)
	checkDashboardLayout(t, want)

	dashboard.LastScan, dashboard.Audit = nil, []AuditEntry{}

	empty, err := dashboard.Encode()
	if err != nil {
		t.Fatal(err)
	}

	checkDashboardLayout(t, empty)
}

func checkDashboardLayout(t *testing.T, want []byte) {
	t.Helper()

	var document map[string]json.RawMessage
	if err := json.Unmarshal(want, &document); err != nil {
		t.Fatal(err)
	}

	for _, indent := range []string{"", " ", "\t"} {
		wire, err := json.MarshalIndent(document, "", indent)
		if err != nil {
			t.Fatal(err)
		}

		decoded, err := DecodeDashboard(wire)
		if err != nil {
			t.Fatal(err)
		}

		got, err := decoded.Encode()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("canonical bytes changed after decoding reordered snapshot: %v", err)
		}
	}
}

func TestDocumentLimitIncludesEscapingIndentationAndNewline(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		value := []string{"é&", hegel.Draw(ht, hegel.Text())}

		want, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			ht.Fatal(err)
		}

		want = append(want, '\n')
		for _, delta := range []int{-1, 0, 1} {
			got, err := encodeDocument(value, len(want)+delta, errDashboardTooLarge)
			if delta < 0 {
				if !errors.Is(err, errDashboardTooLarge) || got != nil {
					ht.Fatalf("oversized document encoded %d bytes, error %v", len(got), err)
				}
			} else if err != nil || !bytes.Equal(got, want) {
				ht.Fatalf("encoded %q, want %q, error %v", got, want, err)
			}
		}
	}, hegel.WithTestCases(1000))
}

func TestDashboardFixtureShowsAnIncompleteScan(t *testing.T) {
	t.Parallel()

	_, dashboard := readDashboardFixture(t)

	scan := dashboard.LastScan
	if scan == nil || scan.Status != ScanIncomplete || len(scan.MissingRepositories) == 0 || scan.CompleteRepositories >= scan.Inventory.Repositories {
		t.Fatalf("last scan = %+v, want an incomplete scan with missing repository coverage", scan)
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
		{name: "failed repair", op: Operation{Kind: operation.KindRepair, Status: operation.StatusFailed, Outcome: operation.OutcomeValidationExhausted, Budget: budget, Attempts: make([]Attempt, 2)}, want: "Validation failed · 2 of 3 attempts"},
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

func TestRecordEncodingLimit(t *testing.T) {
	for _, size := range []int{MaxRecordBytes - 1, MaxRecordBytes, MaxRecordBytes + 1} {
		value := strings.Repeat("x", size-3) // JSON quotes and final newline.

		data, err := EncodeRecord(value)
		if size > MaxRecordBytes {
			if !errors.Is(err, ErrInvalidRecord) || data != nil {
				t.Fatalf("encoded oversized record of %d bytes, error %v", len(data), err)
			}

			continue
		}

		var decoded string
		if err != nil || len(data) != size || DecodeRecord(data, &decoded) != nil || decoded != value {
			t.Fatalf("record at %d bytes did not round-trip, error %v", size, err)
		}
	}
}
