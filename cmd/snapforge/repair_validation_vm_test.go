package main

import (
	"encoding/json"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/validation"
)

func TestGuestReportBindsBaseTreeAndPatch(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		sha := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true))
		patch := "sha256:" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{64}`, true))
		input := validation.Input{BaseSHA: sha, TreeSHA: sha, PatchDigest: patch}
		report := validation.Report{
			SchemaVersion: "snapforge-validation-report-v1", BaseSHA: sha, TreeSHA: sha, PatchDigest: patch, Outcome: "validator-unavailable",
		}

		data, err := json.Marshal(report)
		if err != nil {
			ht.Fatalf("encode guest evidence: %v", err)
		}

		if _, err := validation.DecodeGuestReport(data, input); err != nil {
			ht.Fatalf("verify exact guest evidence: %v", err)
		}

		switch hegel.Draw(ht, hegel.Integers[int](0, 2)) {
		case 0:
			input.BaseSHA += "0"
		case 1:
			input.TreeSHA += "0"
		case 2:
			input.PatchDigest += "0"
		}

		if _, err := validation.DecodeGuestReport(data, input); err == nil {
			ht.Fatal("guest report was accepted for a different candidate")
		}
	}, hegel.WithTestCases(30))
}

func TestValidateCommandReportsGuestPolicyRefusal(t *testing.T) {
	outcome, err := validationCommandOutcome(errValidationGuest)
	if err != nil || outcome != "validator-unavailable" {
		t.Fatalf("map the guest's typed unavailable report: outcome=%q error=%v", outcome, err)
	}
}
