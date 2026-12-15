package validation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestGuestReportBindsBaseTreeAndPatch(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		base := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))

		tree := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))
		if tree == base {
			tree = "0" + base[1:]
			if base[0] == '0' {
				tree = "1" + base[1:]
			}
		}

		patch := operation.PayloadDigest(hegel.Draw(ht, hegel.Binary(0, 256)))
		report := Report{
			SchemaVersion: "snapforge-validation-report-v1", BaseSHA: base, TreeSHA: tree, PatchDigest: patch, Outcome: "validator-unavailable",
		}

		data, err := json.Marshal(report)
		if err != nil {
			ht.Fatal(err)
		}

		input := Input{BaseSHA: base, TreeSHA: tree, PatchDigest: patch}
		if got, err := DecodeGuestReport(data, input); err != nil || got.Outcome != report.Outcome || len(got.Evidence) != 0 {
			ht.Fatalf("verify preflight report: %+v %v", got, err)
		}

		for _, other := range []Input{
			{BaseSHA: tree, TreeSHA: tree, PatchDigest: patch},
			{BaseSHA: base, TreeSHA: base, PatchDigest: patch},
			{BaseSHA: tree, TreeSHA: base, PatchDigest: patch},
			{BaseSHA: base, TreeSHA: tree, PatchDigest: operation.PayloadDigest([]byte(patch + "!"))},
		} {
			if _, err := DecodeGuestReport(data, other); !errors.Is(err, ErrInvalidGuestReport) {
				ht.Fatalf("wrong binding %+v: %v", other, err)
			}
		}
	}, hegel.WithTestCases(1000))
}

func TestGuestReportFollowsParityOrder(t *testing.T) {
	registry, err := NewParity()
	if err != nil {
		t.Fatal(err)
	}

	ids := operation.RequiredRepairValidators()

	var passed []Result
	for _, v := range registry.validators {
		passed = append(passed, Result{ValidatorID: v.ID(), Status: "passed"})
	}

	if len(passed) != len(ids) {
		t.Fatal("wrong number of parity validators")
	}

	check := func(outcome string, rows []Result, valid bool) {
		t.Helper()

		wire, err := json.Marshal(Report{SchemaVersion: ReportSchemaVersion, Outcome: outcome, Evidence: rows})
		if err != nil {
			t.Fatal(err)
		}

		report, err := DecodeGuestReport(wire, Input{})
		if valid && (err != nil || report.Outcome != outcome || len(report.Evidence) != len(rows)) || !valid && !errors.Is(err, ErrInvalidGuestReport) {
			t.Fatalf("%s with %v rows: error %v, expected valid=%v", outcome, len(rows), err, valid)
		}
	}
	check("validated", passed, true)
	check("unknown", passed, false)
	check("validation-failed", nil, false)
	check("validator-unavailable", nil, true)
	check("validated", append(slices.Clone(passed), passed[0]), false)

	for i, id := range ids {
		if passed[i].ValidatorID != id {
			t.Fatalf("validator %d = %s, want %s", i, passed[i].ValidatorID, id)
		}

		check("validated", passed[:i], false)
		rows := slices.Clone(passed)
		rows[i].ValidatorID = ids[(i+1)%len(ids)]
		check("validated", rows, false)

		rows[i] = passed[i]
		if i > 0 {
			rows[i], rows[i-1] = rows[i-1], rows[i]
			check("validated", rows, false)
			rows = slices.Clone(passed)
		}

		rows[i].Commands = make([]CommandResult, 64)
		check("validated", rows, true)
		rows[i].Commands = append(rows[i].Commands, CommandResult{})
		check("validated", rows, false)

		rows[i] = passed[i]
		for outcome, status := range map[string]string{"validation-failed": "failed", "validator-unavailable": "unavailable"} {
			check(outcome, passed[:i+1], false)
			rows[i] = Result{ValidatorID: id, Status: status}
			check(outcome, rows[:i+1], true)
			check("validated", rows, false)

			if i+1 < len(ids) {
				rows[i+1].Status = status
				check(outcome, rows[:i+2], false)
				rows[i+1] = passed[i+1]
			}
		}
	}
}

func TestGuestPreflightHasNoValidatorResult(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := os.WriteFile(filepath.Join(dir, "lxc"), []byte(`#!/bin/sh
echo '{"schema_version":"snapforge-validation-report-v1","outcome":"validator-unavailable","validators":[]}'
`), 0o700); err != nil {
		t.Fatal(err)
	}

	rows, err := receiveValidationGuest(t.Context(), "fixture", Input{OutputDir: dir})
	if len(rows) != 0 || !IsUnavailable(err) {
		t.Fatalf("guest preflight returned %+v, %v", rows, err)
	}
}

func TestCancelledGuestValidationPreservesCause(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := (LXDRunner{}).Validate(ctx, Input{Workspace: t.TempDir()})
	if !errors.Is(err, context.Canceled) || IsUnavailable(err) || IsRejected(err) {
		t.Fatalf("cancelled candidate verification: %v", err)
	}
}
