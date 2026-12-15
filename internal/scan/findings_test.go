package scan

import (
	"fmt"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestFindingIdentityIsStableAcrossObservationReferences(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		repository := "snapcrafters/" + hegel.Draw(ht, hegel.FromRegex(`[a-z][a-z0-9-]{0,15}`, true))
		kind := hegel.Draw(ht, hegel.FromRegex(`[a-z][a-z0-9-]{0,20}`, true))
		headSHA := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 1<<53))
		attempt := hegel.Draw(ht, hegel.Integers(1, 20))
		observed := map[string]any{"failed_runs": []any{map[string]any{
			"id": runID, "run_attempt": attempt, "workflow_kind": kind, "head_sha": headSHA,
			"name": hegel.Draw(ht, hegel.Text().MaxSize(80)),
		}}}
		firstTime := time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_800_000_000)), 0).UTC()

		first, _, err := extractFindings(repository, "scan:first", observed, firstTime)
		if err != nil {
			ht.Fatalf("extract first finding: %v", err)
		}

		second, _, err := extractFindings(repository, "scan:second", observed, firstTime.Add(time.Hour))
		if err != nil {
			ht.Fatalf("extract second finding: %v", err)
		}

		if len(first) != 1 || len(second) != 1 {
			ht.Fatalf("finding counts = %d and %d, want one", len(first), len(second))
		}

		if first[0].ID != second[0].ID || first[0].Fingerprint != "failed-run:"+kind+":"+headSHA {
			ht.Fatal("finding identity changed across observations")
		}

		if first[0].ObservationRef != "scan:first" || second[0].ObservationRef != "scan:second" ||
			!second[0].LastSeenAt.After(first[0].LastSeenAt) {
			ht.Fatal("finding provenance or scan timestamps were not carried")
		}

		wantURL := fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", repository, runID, attempt)
		if first[0].SourceURL != wantURL || first[0].Status != observation.FindingOpen || !operation.IsDiagnostic(first[0].Summary) {
			ht.Fatal("finding source, status or redacted summary is invalid")
		}
	})
}

func TestDuplicateFailureIdentityCannotBorrowAnotherAttemptsEvidence(t *testing.T) {
	for _, attempt := range []int{0, 2} {
		observed := map[string]any{"failed_runs": []any{
			map[string]any{"id": 1, "run_attempt": 1, "workflow_kind": "release", "head_sha": "abc"},
			map[string]any{"id": 1, "run_attempt": attempt, "workflow_kind": "release", "head_sha": "abc"},
		}}

		findings, runs, err := extractFindings("owner/project", "scan:test", observed, time.Unix(1, 0))
		if err == nil || len(findings) != 0 || len(runs) != 0 {
			t.Fatalf("attempt %d: ambiguous findings %v, runs %v, error %v", attempt, findings, runs, err)
		}
	}
}
