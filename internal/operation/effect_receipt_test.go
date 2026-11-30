package operation

import (
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestEffectReceiptRejectsUnsafeLinks(t *testing.T) {
	const valid = "https://github.com/snapcrafters/example/pull/17"

	candidates := []string{
		valid,
		"",
		"http://github.com/snapcrafters/example/pull/17",
		"https://evil.example/snapcrafters/example/pull/17",
		"https://github.com@evil.example/snapcrafters/example/pull/17",
		valid + "?token=secret",
		valid + "#fragment",
	}

	hegel.Test(t, func(ht *hegel.T) {
		candidate := candidates[hegel.Draw(ht, hegel.Integers(0, len(candidates)-1))]
		receipt := EffectReceipt{
			Effect: EffectPullRequest, Repository: "snapcrafters/example", URL: candidate, Number: 17,
			RecordedAt: time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC),
		}

		err := receipt.Validate()

		wantValid := candidate == valid || candidate == ""
		if (err == nil) != wantValid {
			ht.Fatalf("receipt URL %q validation error = %v, want valid = %t", candidate, err, wantValid)
		}
	})
}

func TestEffectReceiptBelongsOnlyToApply(t *testing.T) {
	envelope := Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-one", OperationID: "op-decision-one", Kind: KindDecision,
		Status: StatusSucceeded, Outcome: OutcomeApproved, OccurredAt: time.Now(), RequestID: "req-one",
		Run:     &Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 1, Attempt: 1},
		Receipt: &EffectReceipt{Effect: EffectRerun, Repository: "snapcrafters/example", RecordedAt: time.Now()},
	}

	if err := envelope.Validate(); err == nil {
		t.Fatal("decision envelope with an apply receipt was accepted")
	}
}
